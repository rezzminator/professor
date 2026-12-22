package call

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

type fakeTmux struct {
	capture, windowName string
}

func (fake *fakeTmux) Capture(context.Context, string, string, bool) (string, error) {
	return fake.capture, nil
}

func (*fakeTmux) SendLiteral(context.Context, string, string, string) error { return nil }

func (*fakeTmux) SendKey(context.Context, string, string, string) error { return nil }

func (fake *fakeTmux) WindowName(context.Context, string, string) (string, error) {
	return fake.windowName, nil
}

func newTestEngine(t *testing.T, dependencies Dependencies) *Engine {
	t.Helper()
	if dependencies.Tmux == nil {
		dependencies.Tmux = &fakeTmux{}
	}
	if dependencies.Env == nil {
		dependencies.Env = &paths.MapEnv{}
	}
	if dependencies.Identifier == nil {
		dependencies.Identifier = fakeIdentifier{err: resolve.ErrNotInChat}
	}
	if dependencies.WarningWriter == nil {
		dependencies.WarningWriter = io.Discard
	}
	engine, err := New(dependencies)
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

type fakeIdentifier struct {
	identity resolve.Identity
	err      error
}

func (fake fakeIdentifier) Identify(context.Context) (resolve.Identity, error) {
	return fake.identity, fake.err
}

// fakeNames is a roster answering the sender's name lookup.
type fakeNames struct {
	name string
	// nameless is a roster that lists the sender under no name.
	nameless bool
	err      error
}

func (fake *fakeNames) SenderName(context.Context, resolve.Identity) (string, bool, error) {
	return fake.name, fake.name != "" || fake.nameless, fake.err
}

// TestOutgoingSender: who a delivery signs as. A stated sender wins
// over this process's own identity; the label is the roster's name, else the
// pane's 🔖 statusline, else a Codex chat's tmux window name.
func TestOutgoingSender(t *testing.T) {
	codex := resolve.Identity{
		Session: "cx-1700000000-1-1", SocketPath: "/jail/cx", Pane: "%3",
		Engine: string(pfmengine.Codex), ID: "thread-xyz",
	}
	claude := resolve.Identity{Session: "cc-1-2-3", SocketPath: "/jail/cc", Engine: string(pfmengine.Claude)}
	const marked = "🥇 │ 🔖 Operator │ status\n❯ "
	stated := map[string]string{
		SenderSessionEnv: "cx-9", SenderLabelEnv: "WAVE", SenderIDEnv: "019ffd1e",
	}
	for _, tc := range []struct {
		name           string
		env            map[string]string
		identity       resolve.Identity
		identifyErr    error
		roster         fakeNames
		screen, window string
		want           Sender
		warning        string
	}{
		{name: "stated", env: stated, identity: claude, want: Sender{Session: "cx-9", Label: "WAVE", UUID: "019ffd1e"}},
		{
			name: "no identity", identifyErr: resolve.ErrNotInChat,
			warning: "pfm: identify message sender: " + resolve.ErrNotInChat.Error() + "\n",
		},
		{
			name: "identity without a session", identity: resolve.Identity{ID: "x"},
			warning: "pfm: identify message sender: resolved caller has no session\n",
		},
		{
			name: "roster name over the statusline", identity: claude, roster: fakeNames{name: "Renamed"},
			screen: marked, want: Sender{Session: "cc-1-2-3", Label: "Renamed"},
		},
		{
			name: "unreadable roster read around", identity: claude, roster: fakeNames{err: errors.New("busy")},
			screen: marked, want: Sender{Session: "cc-1-2-3", Label: "Operator"}, warning: "pfm: sender label: busy\n",
		},
		{
			name: "codex window name", identity: codex, screen: "› ", window: " Fleet Porter ",
			want: Sender{Session: codex.Session, UUID: "thread-xyz", Label: "Fleet Porter"},
		},
		{
			name: "a nameless codex chat takes no window name", identity: codex, roster: fakeNames{nameless: true},
			screen: "› ", window: "fix the build and th", want: Sender{Session: codex.Session, UUID: "thread-xyz"},
		},
		{
			name: "codex window wearing the engine's word", identity: codex, screen: "› ", window: "Codex",
			want: Sender{Session: codex.Session, UUID: "thread-xyz"},
		},
		{
			name: "a claude chat takes no window name", identity: claude, screen: "❯ ", window: "Fleet Porter",
			want: Sender{Session: "cc-1-2-3"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var warnings strings.Builder
			engine := newTestEngine(t, Dependencies{
				Tmux:          &fakeTmux{capture: tc.screen, windowName: tc.window},
				Identifier:    fakeIdentifier{identity: tc.identity, err: tc.identifyErr},
				Names:         &tc.roster,
				Env:           &paths.MapEnv{Values: tc.env},
				WarningWriter: &warnings,
			})
			if got := engine.OutgoingSender(context.Background()); got != tc.want || warnings.String() != tc.warning {
				t.Fatalf("OutgoingSender = %+v, warnings %q; want %+v, %q", got, warnings.String(), tc.want, tc.warning)
			}
		})
	}
}

// A sender's label is read per delivery: a rename lands in the roster first.
func TestOutgoingSenderReadsTheLabelEveryTime(t *testing.T) {
	names := &fakeNames{name: "before"}
	engine := newTestEngine(t, Dependencies{
		Names:      names,
		Identifier: fakeIdentifier{identity: resolve.Identity{Session: "cc-1-2-3"}},
	})
	first := engine.OutgoingSender(context.Background()).Label
	names.name = "after"
	if second := engine.OutgoingSender(context.Background()).Label; first != "before" || second != "after" {
		t.Fatalf("labels = %q then %q, want before then after", first, second)
	}
}
