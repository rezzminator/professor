package chatrouter

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// An engine that never begins a session is given 90 seconds after its launch, no more.
func TestNewGivesUpOnAnEngineThatBeginsNoSession(t *testing.T) {
	rig := bearing(t)
	looks := 0
	rig.fake.Answer = func(call FakeCall) FakeAnswer {
		if call.Tool == "resolve" {
			looks++
			return FakeAnswer{
				JSON: map[string]any{
					"chat_id":    "c1",
					"session_id": "pending:c1",
					"engine":     "claude",
					"state":      "working",
				},
			}
		}
		return FakeAnswer{JSON: map[string]any{"address": "w1", "chat_id": "c1", "outcome": "undelivered"}}
	}
	fake := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	var got Born
	var err error
	testwait.Drive(t, "the launch to give up", fake, func() {
		got, err = rig.verbs.New(testwait.Context(t), NewRequest{
			LaunchInput: LaunchInput{Engine: pfmengine.Claude, Account: 1, Directory: rig.dir, Name: "w1"},
			Terminal:    inTmux(), Prompt: "hi", Clock: fake,
		})
	})
	_, code, turn := refused(got.TurnErr)
	want := `w1 never recorded the prompt — its engine began no session; attach it and look: pfm chat open "w1"`
	if err != nil || code != 6 || turn != want || looks != 91 {
		t.Fatalf("New = %v, %q (%d) after %d looks; want %q (6) after 91", err, turn, code, looks, want)
	}
}

// An awaited birth reads its turn as Ask reads one.
func TestNewReadsAnAwaitedTurnThatRanOut(t *testing.T) {
	rig := bearing(t, FakeAnswer{JSON: map[string]any{"chat_id": "c1", "outcome": "timeout"}})
	got, err := rig.verbs.New(context.Background(), NewRequest{
		LaunchInput: LaunchInput{Engine: pfmengine.Codex, Account: 1, Directory: rig.dir, Name: "w1"},
		Terminal:    inTmux(), Prompt: "hi", Await: true, Timeout: 30, Settle: 2,
	})
	if err != nil || !errors.Is(got.TurnErr, headless.ErrAwaitTimeout) {
		t.Fatalf("New = %v, turn %v; want the await's timeout", err, got.TurnErr)
	}
	want := []string{
		`new {"args":["hi"],"directory":"{dir}","engine":"codex","home":"{home}/.codex","json":true,"name":"w1",` +
			`"settle":"2","terminal":"tmux","wait":"30"}` + tmuxPlace,
	}
	if told := rig.told(t); !reflect.DeepEqual(told, want) {
		t.Fatalf("told %q, want %q", told, want)
	}
}
