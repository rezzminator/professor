package chatrouter

import (
	"context"
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Whoami with no target outside a chat answers in pfm's own words; any other refusal is not absence.
func TestWhoamiOutsideAChatIsNotInChat(t *testing.T) {
	bin := t.TempDir() + "/crosschat"
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		exit      int
		notInChat bool
	}{
		{codeUsage, true},
		{1, false},
	} {
		fake := &FakeCrosschat{Answer: func(FakeCall) FakeAnswer {
			return FakeAnswer{Exit: test.exit, Text: "crosschat: refused", Failed: true}
		}}
		verbs := Verbs{Env: &paths.MapEnv{Values: map[string]string{EnvBin: bin}}, Runner: fake.Runner(bin, nil)}
		_, _, err := verbs.Whoami(context.Background(), "")
		if err == nil || errors.Is(err, resolve.ErrNotInChat) != test.notInChat {
			t.Errorf("Whoami on exit %d = %v, want not-in-chat %v", test.exit, err, test.notInChat)
		}
	}
}

// A pane that closed after crosschat named it is an error, never a chat without a tmux session.
func TestAPaneThatIsGoneIsNotAnEmptySession(t *testing.T) {
	row := FakeAnswer{JSON: map[string]any{
		"chat_id": "c-1", "session_id": "s-1", "engine": "claude", "name": "w1", "state": "idle",
		"terminal": "tmux:/run/tmux/cc-seat:%7",
	}}
	verbs, _ := over(t, nil, row, row)
	verbs.Panes = func(context.Context, string) (map[string]PaneFacts, error) { return nil, nil }
	_, err := verbs.Resolve(context.Background(), "w1", "")
	if want := `the tmux pane %7 of "w1" is gone`; errText(err) != want {
		t.Errorf("Resolve = %q, want %q", errText(err), want)
	}
	_, _, err = verbs.Whoami(context.Background(), "w1")
	if want := `the tmux pane %7 of "w1" is gone`; errText(err) != want {
		t.Errorf("Whoami = %q, want %q", errText(err), want)
	}
}
