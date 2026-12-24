package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func mustFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// codexHeld is a source daemon holding body for every Codex home, fetched age
// before now and failing since once past five minutes; "" is a source that
// never answered well.
func codexHeld(now time.Time, body string, age time.Duration) func(string, string) (source.Answer, error) {
	return func(name, key string) (source.Answer, error) {
		answer := source.Answer{Source: name, Key: key}
		if name != pfmconfig.StatuslineSourceCodexQuota {
			return answer, nil
		}
		if body == "" {
			answer.Error = name + ": exit status 1"
			return answer, nil
		}
		answer.Value, answer.GoodAt = json.RawMessage(body), now.Add(-age)
		if age > 5*time.Minute {
			answer.Error = name + ": exit status 1"
		}
		return answer, nil
	}
}

func TestCodexQuotaSourceReadsTheAppServerAnswer(t *testing.T) {
	answer := func(limits string) string {
		return `{"id":0,"result":{}}` + "\n" + `{"id":1,"result":{"rateLimits":` + limits + `}}` + "\n"
	}
	for _, tc := range []struct {
		name, output, want, err string
		failed                  error
	}{
		{name: "both windows and credits", output: answer(`{"primary":{"usedPercent":1},"secondary":{"usedPercent":2},"planType":"plus","credits":{"balance":"9"},"limitId":"x"}`), want: `{"credits":"9","planType":"plus","primary":{"usedPercent":1},"secondary":{"usedPercent":2}}`},
		{name: "no window is an answer", output: answer(`{"planType":"pro"}`), want: `{"planType":"pro","primary":null,"secondary":null}`},
		{name: "no rate limits", output: `{"id":1,"result":{}}`, err: "response id=1 from App Server omitted rateLimits"},
		{name: "no reply", output: `not json`, err: "response from App Server omitted id=1 rate limits"},
		{name: "the read fails", failed: errors.New("no codex"), err: "no codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			quota := codexQuotaSourceReading(func(home string) string { return "codex-of-" + home },
				func(_ context.Context, binary, home string) ([]byte, error) {
					asked = []string{binary, home}
					return []byte(tc.output), tc.failed
				})
			value, err := quota.Fetch(context.Background(), "/h")
			if !slices.Equal(asked, []string{"codex-of-/h", "/h"}) {
				t.Fatalf("read with %q, want the home's binary and home", asked)
			}
			if tc.err != "" {
				if err == nil || err.Error() != tc.err {
					t.Fatalf("err %v, want %q", err, tc.err)
				}
				return
			}
			body, marshalErr := json.Marshal(value)
			if err != nil || marshalErr != nil || string(body) != tc.want {
				t.Fatalf("value %s (%v %v), want %s", body, err, marshalErr, tc.want)
			}
		})
	}
	recorded, err := parseCodexRateLimits(mustFixture(t, "gpt-app-server.jsonl"))
	if err != nil || recorded["planType"] != "plus" {
		t.Fatalf("recorded answer: %v %v, want planType plus", recorded, err)
	}
}

func TestEachCodexHomeRunsItsOwnBinary(t *testing.T) {
	machine := pfmconfig.Config{
		Codex: pfmconfig.Codex{Binary: "codex-machine"},
		CodexAccounts: []pfmconfig.CodexAccount{
			{ID: 2, Home: "/h/one"},
			{ID: 3, Home: "/h/two", Prefs: &pfmconfig.CodexPrefs{Binary: "codex-two"}},
		},
	}
	binary := codexBinaries(machine)
	got := []string{binary("/h/two"), binary("/h/one")}
	if want := []string{"codex-two", "codex-machine"}; !slices.Equal(got, want) {
		t.Fatalf("binaries %q, want %q", got, want)
	}
}

// Fifteen chats render against one daemon whose Codex read always fails: one
// read per backoff step, and no render reads anything itself.
func TestFifteenChatsShareOneFailingCodexReadPerBackoffStep(t *testing.T) {
	const chats = 15
	epoch := time.Unix(1_786_838_400, 0)
	fake := clock.NewFake(epoch)
	var reads []int
	quota := codexQuotaSourceReading(func(string) string { return "codex" },
		func(context.Context, string, string) ([]byte, error) {
			reads = append(reads, int(fake.Now().Sub(epoch).Seconds()))
			return nil, errors.New("exit status 1")
		})
	daemon := source.NewDaemon([]source.Source{quota}, fake, &bytes.Buffer{})
	defer daemon.Close()
	runtime := weeklyRuntime(t)
	runtime.Now = fake.Now
	var newest source.Answer
	runtime.Source = func(name, key string) (source.Answer, error) {
		newest = daemon.Answer(source.Request{Source: name, Key: key})
		return newest, nil
	}
	render := func() string {
		lines := weeklyLines(t, runtime, `{}`)
		return styleANSI.ReplaceAllString(lines[len(lines)-1], "")
	}
	home := pfmengine.MustLookup(pfmengine.Codex).DefaultRoots(runtime.Home)[0]
	fails := 0
	for second := 0; second <= 90; second++ {
		daemon.Tick()
		for range chats {
			render()
		}
		if second == 0 || second == 30 || second == 90 {
			fails++
			testwait.Until(t, "the failed read recorded", func() (bool, string) {
				answer := daemon.Answer(source.Request{Source: quota.Name, Key: home})
				return answer.Fails == fails, newest.Error
			})
		}
		fake.Advance(time.Second)
	}
	daemon.Close()
	if want := []int{0, 30, 90}; !slices.Equal(reads, want) {
		t.Fatalf("Codex read at %v by %d chats, want %v", reads, chats, want)
	}
	if last := render(); !strings.HasSuffix(last, " codex-7d: no data") {
		t.Fatalf("a failing source renders %q, want codex-7d: no data", last)
	}
}
