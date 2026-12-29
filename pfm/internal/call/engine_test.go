package call

import (
	"context"
	"errors"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

func TestStatedSession(t *testing.T) {
	for want, env := range map[string]map[string]string{
		"cx-9": {SenderSessionEnv: "cx-9"},
		"":     {},
	} {
		if got := StatedSession(&paths.MapEnv{Values: env}); got != want {
			t.Fatalf("StatedSession(%v) = %q, want %q", env, got, want)
		}
	}
}

func TestSenderRetriesAnUnprovenIdentity(t *testing.T) {
	identifier := &recoveringSenderIdentifier{}
	engine := newTestEngine(t, Dependencies{Identifier: identifier})
	engine.OutgoingSender(context.Background())
	if got := engine.OutgoingSender(context.Background()); got.Session != "cc-proven" || identifier.calls != 2 {
		t.Fatalf("sender cached an unproven answer: %+v calls=%d", got, identifier.calls)
	}
}

type recoveringSenderIdentifier struct{ calls int }

func (i *recoveringSenderIdentifier) Identify(context.Context) (resolve.Identity, error) {
	i.calls++
	if i.calls == 1 {
		return resolve.Identity{}, errors.New("caller not registered yet")
	}
	return resolve.Identity{Session: "cc-proven", SocketPath: "/jail/cc-proven", Pane: "%1"}, nil
}

// TestCaptureLabelAcceptsTheRetiredMedal keeps 🍀 in the label anchor: the
// account is gone, but chats labelled while it was live still render it.
func TestCaptureLabelAcceptsTheRetiredMedal(t *testing.T) {
	for _, medal := range []string{"🥇", "🥈", "🥉", "🍀"} {
		line := medal + " │ 🔖 Operator │ ctx 12%"
		if label := captureLabel("noise\n" + line + "\nmore"); label != "Operator" {
			t.Fatalf("captureLabel(%q) = %q, want Operator", line, label)
		}
	}
	if label := captureLabel("🔖 Operator │ no medal here"); label != "" {
		t.Fatalf("medal-less line produced a label: %q", label)
	}
}
