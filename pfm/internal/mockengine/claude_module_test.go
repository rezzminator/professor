package mockengine

import (
	"os"
	"path/filepath"
	"testing"
)

// The module types the command an order stands for and answers it in the file the order names; one the mock does
// not play is refused there, and one naming no file is dropped.
func TestTheModuleTypesAnOrdersCommandAndAnswersIt(t *testing.T) {
	for _, row := range []struct{ kind, typed, answer string }{
		{"rename", "/rename Fix login", `{"error":""}`},
		{orderStop, commandExit, `{"error":""}`},
		{"retune", "", `{"error":"the mock plays no retune"}`},
	} {
		live := &claudeLive{frames: make(chan string, 1)}
		ack := filepath.Join(t.TempDir(), "ack")
		live.perform(`{"kind":"` + row.kind + `","arg":"Fix login","ack":"` + ack + `"}`)
		close(live.frames)
		answer, err := os.ReadFile(ack)
		if typed := <-live.frames; err != nil || typed != row.typed || string(answer) != row.answer {
			t.Errorf(
				"%s: typed %q, answered %q, %v; want %q and %q",
				row.kind,
				typed,
				answer,
				err,
				row.typed,
				row.answer,
			)
		}
	}
	live := &claudeLive{frames: make(chan string, 1)}
	live.perform(`{"kind":"stop"}`)
	if len(live.frames) != 0 {
		t.Errorf("an order naming no answer file typed %q", <-live.frames)
	}
}
