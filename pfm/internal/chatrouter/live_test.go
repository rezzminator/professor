package chatrouter

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// startsCounted counts the processes started through its Runner.
type startsCounted struct {
	deps.Runner
	starts atomic.Int64
}

func (runner *startsCounted) Start(
	ctx context.Context, argv []string, options deps.StartOptions,
) (deps.Process, error) {
	runner.starts.Add(1)
	return runner.Runner.Start(ctx, argv, options)
}

// One crosschat answers both halves of a reading; a half it refuses is an error beside the other.
func TestLiveReadsStatesAndFiresFromOneCrosschat(t *testing.T) {
	states := FakeAnswer{JSON: map[string]any{"chats": []any{map[string]any{"session_id": "s-1", "state": "busy"}}}}
	fired := FakeAnswer{JSON: []map[string]any{{"schedule_id": 1, "to": "w1", "last_at": "2026-10-11 11:00:00"}}}
	refused := FakeAnswer{Exit: 1, Text: "crosschat: registry locked", Failed: true}
	for _, row := range []struct {
		name    string
		answers []FakeAnswer
		want    string
	}{
		{"both", []FakeAnswer{states, fired, resolvedAs("idle", "")}, "map[s-1:busy] 1 <nil>"},
		{"no states", []FakeAnswer{refused, fired, resolvedAs("idle", "")}, "map[] 1 registry locked"},
		{"no fires", []FakeAnswer{states, refused}, "map[s-1:busy] 0 registry locked"},
	} {
		t.Run(row.name, func(t *testing.T) {
			verbs, _ := over(t, acting(t), row.answers...)
			counted := &startsCounted{Runner: verbs.Runner}
			verbs.Runner = counted
			reading, err := verbs.Live(t.Context())
			if got := fmt.Sprintf("%v %d %v", reading.States, len(reading.Fired), err); got != row.want {
				t.Errorf("Live = %s; want %s", got, row.want)
			}
			if starts := counted.starts.Load(); starts != 1 {
				t.Errorf("crosschat started %d times; want 1", starts)
			}
		})
	}
}

// A chat crosschat does not hold running is unknown, never idle.
func TestLiveReadingBusyAndWaiting(t *testing.T) {
	reading := LiveReading{States: map[string]string{"b": stateBusy, "w": stateWaiting}}
	for _, row := range []struct {
		session              string
		busy, known, waiting bool
	}{
		{session: "b", busy: true, known: true},
		{session: "w", known: true, waiting: true},
		{session: "gone"},
	} {
		busy, known := reading.Busy(row.session)
		if busy != row.busy || known != row.known || reading.Waiting(row.session) != row.waiting {
			t.Errorf("%s: busy %t known %t waiting %t, want %t %t %t",
				row.session, busy, known, reading.Waiting(row.session), row.busy, row.known, row.waiting)
		}
	}
}
