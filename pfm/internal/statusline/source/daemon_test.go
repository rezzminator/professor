package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

var epoch = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// scripted is a source whose fetches run fetch, counting how many run at once.
type scripted struct {
	mu            sync.Mutex
	runs          int
	running, most int
	fetch         func(ctx context.Context, run int) (any, error)
}

func (s *scripted) source() Source {
	return Source{
		Name: "git", TTL: 5 * time.Second, Timeout: 2 * time.Second,
		Fetch: func(ctx context.Context, _ string) (any, error) {
			s.mu.Lock()
			s.runs++
			run := s.runs
			s.running++
			s.most = max(s.most, s.running)
			s.mu.Unlock()
			defer func() { s.mu.Lock(); s.running--; s.mu.Unlock() }()
			return s.fetch(ctx, run)
		},
	}
}

func (s *scripted) counts() (runs, most int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs, s.most
}

func TestConcurrentAsksShareOneFetchAndNeverWait(t *testing.T) {
	release := make(chan struct{})
	script := &scripted{fetch: func(context.Context, int) (any, error) { <-release; return "main", nil }}
	daemon := NewDaemon([]Source{script.source()}, clock.NewFake(epoch), &bytes.Buffer{})
	defer daemon.Close()
	request := Request{Source: "git", Key: "/repo"}
	var asks sync.WaitGroup
	answers := make([]Answer, 50)
	for index := range answers {
		asks.Go(func() { answers[index] = daemon.Answer(request) })
	}
	asks.Wait() // returns with the fetch still held: no ask waits on it
	for _, answer := range answers {
		if answer.Value != nil || answer.Error != "" {
			t.Fatalf("an ask during the first fetch = %+v, want neither value nor error", answer)
		}
	}
	daemon.Tick()
	close(release)
	daemon.fetches.Wait()
	if runs, _ := script.counts(); runs != 1 || string(daemon.Answer(request).Value) != `"main"` {
		t.Fatalf("%d fetches, value %s; want 1 and \"main\"", runs, daemon.Answer(request).Value)
	}
}

func TestFetchCapHoldsOverEveryKey(t *testing.T) {
	entered, release := make(chan struct{}, 5), make(chan struct{})
	script := &scripted{fetch: func(context.Context, int) (any, error) {
		entered <- struct{}{}
		<-release
		return 1, nil
	}}
	daemon := NewDaemon([]Source{script.source()}, clock.NewFake(epoch), &bytes.Buffer{})
	defer daemon.Close()
	for key := range 5 {
		daemon.Answer(Request{Source: "git", Key: fmt.Sprint("/repo", key)})
	}
	for range 4 {
		testwait.Receive(t, "a fetch in each slot", entered)
	}
	testwait.Until(t, "the fifth fetch waiting for a slot", func() (bool, string) {
		return testwait.Blocked("source.(*Daemon).takeSlot")
	})
	close(release)
	daemon.fetches.Wait()
	if runs, most := script.counts(); runs != 5 || most != 4 {
		t.Fatalf("%d fetches, %d at once; want 5 and 4", runs, most)
	}
}

func TestSlowCommandsNeverKeepABuiltInSourceWaiting(t *testing.T) {
	entered, release := make(chan struct{}, 4), make(chan struct{})
	slow := &scripted{fetch: func(context.Context, int) (any, error) {
		entered <- struct{}{}
		<-release
		return 1, nil
	}}
	command := slow.source()
	command.Name, command.Command = "weather", true
	git := &scripted{fetch: func(context.Context, int) (any, error) { return "main", nil }}
	daemon := NewDaemon([]Source{git.source(), command}, clock.NewFake(epoch), &bytes.Buffer{})
	defer daemon.Close()
	for key := range 4 {
		daemon.Answer(Request{Source: "weather", Key: fmt.Sprint(key)})
	}
	for range 2 {
		testwait.Receive(t, "a command in each of its slots", entered)
	}
	testwait.Until(t, "git answering beside four slow commands", func() (bool, string) {
		answer := daemon.Answer(Request{Source: "git", Key: "/repo"})
		return string(answer.Value) == `"main"`, string(answer.Value)
	})
	close(release)
	daemon.fetches.Wait()
	if runs, most := slow.counts(); runs != 4 || most != 2 {
		t.Fatalf("%d commands, %d at once; want 4 and 2", runs, most)
	}
}

// Each row runs the daemon second by second and names the seconds at which a
// fetch started and the second the key was forgotten.
func TestFetchScheduleByLeaseTTLAndBackoff(t *testing.T) {
	always := func(int) bool { return true }
	for _, tc := range []struct {
		name      string
		asks      func(second int) bool
		good      func(run int) bool
		seconds   int
		want      []int
		forgotten int // 0: still held at the end
	}{
		{
			name: "one ask leases 30 s and is forgotten 10 min later", asks: func(s int) bool { return s == 0 },
			good: always, seconds: 700, want: []int{0, 5, 10, 15, 20, 25}, forgotten: 630,
		},
		{
			name: "asks renew the lease", asks: func(s int) bool { return s == 0 || s == 29 },
			good: always, seconds: 70, want: []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55},
		},
		{
			name: "a failing source backs off to 5 min however often it is asked", asks: func(int) bool { return true },
			good: func(int) bool { return false }, seconds: 1100, want: []int{0, 30, 90, 210, 450, 750, 1050},
		},
		{
			name: "one success resets the backoff", asks: func(int) bool { return true },
			good: func(run int) bool { return run == 3 }, seconds: 130, want: []int{0, 30, 90, 95, 125},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := clock.NewFake(epoch)
			var got []int
			script := &scripted{fetch: func(_ context.Context, run int) (any, error) {
				got = append(got, int(fake.Now().Sub(epoch).Seconds()))
				if tc.good(run) {
					return run, nil
				}
				return nil, errors.New("broken")
			}}
			daemon := NewDaemon([]Source{script.source()}, fake, &bytes.Buffer{})
			defer daemon.Close()
			forgotten := 0
			for second := range tc.seconds {
				daemon.Tick()
				if tc.asks(second) {
					daemon.Answer(Request{Source: "git", Key: "/repo"})
				}
				daemon.fetches.Wait()
				if forgotten == 0 && daemon.Idle() {
					forgotten = second
				}
				fake.Advance(time.Second)
			}
			if !slices.Equal(got, tc.want) || forgotten != tc.forgotten {
				t.Fatalf("fetched at %v, forgotten at %d; want %v and %d", got, forgotten, tc.want, tc.forgotten)
			}
		})
	}
}

func TestAFailingSourceKeepsItsLastGoodValueAndIsToldOncePerText(t *testing.T) {
	fake := clock.NewFake(epoch)
	var log bytes.Buffer
	entered := make(chan struct{})
	script := &scripted{fetch: func(ctx context.Context, run int) (any, error) {
		switch run {
		case 1:
			return map[string]int{"modified": 3}, nil
		case 4:
			return nil, errors.New("exit status 128")
		}
		entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	daemon := NewDaemon([]Source{script.source()}, fake, &log)
	defer daemon.Close()
	request := Request{Source: "git", Key: "/repo"}
	daemon.Answer(request)
	daemon.fetches.Wait()
	for _, wait := range []time.Duration{5 * time.Second, 30 * time.Second} { // two timeouts, one text
		fake.Advance(wait)
		daemon.Answer(request)
		testwait.Receive(t, "the fetch running", entered)
		fake.Advance(2 * time.Second)
		daemon.fetches.Wait()
	}
	got, err := json.Marshal(daemon.Answer(request))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"source":"git","key":"/repo","value":{"modified":3},"error":"git: timed out after 2s",` +
		`"fetchedAt":"2030-01-01T00:00:39Z","goodAt":"2030-01-01T00:00:00Z","tookMs":2000,"fails":2,` +
		`"retryAt":"2030-01-01T00:01:39Z"}`; string(got) != want {
		t.Fatalf("answer = %s\nwant     %s", got, want)
	}
	fake.Advance(time.Minute)
	daemon.Answer(request)
	daemon.fetches.Wait()
	if got, want := log.String(), "pfm internal statusline-source: git: timed out after 2s (key /repo)\n"+
		"pfm internal statusline-source: git: exit status 128 (key /repo)\n"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}

func TestARequestNoSourceServesIsAnError(t *testing.T) {
	var log bytes.Buffer
	daemon := NewDaemon([]Source{(&scripted{}).source()}, clock.NewFake(epoch), &log)
	defer daemon.Close()
	daemon.Answer(Request{Source: "gti", Key: "/other"})
	for request, want := range map[Request]string{
		{Source: "gti", Key: "/repo"}: `unknown source "gti"`,
		{Source: "git"}:               "git: empty key",
	} {
		if got := daemon.Answer(request).Error; got != want || !daemon.Idle() {
			t.Errorf("%+v: error %q, idle %t; want %q and nothing held", request, got, daemon.Idle(), want)
		}
	}
	if got, want := log.String(), "pfm internal statusline-source: unknown source \"gti\": the daemon's config names none\n"; got != want {
		t.Fatalf("log = %q, want %q", got, want)
	}
}
