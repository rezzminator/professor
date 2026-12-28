package mockengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A resize redraws the frame showing: the mock writes its lines unwrapped, so
// a terminal that narrows cuts them until the pane paints again.
func TestPaneRedrawsOnResize(t *testing.T) {
	for _, row := range []struct {
		name  string
		open  func(t *testing.T) *tui
		shown string
	}{
		{"idle", func(t *testing.T) *tui {
			session := newFixture(t).claude()
			session.see("❯")
			session.typeRaw("draft")
			return session
		}, "❯ draft"},
		{"mid-turn", func(t *testing.T) *tui {
			session := newFixture(t).claude()
			session.see("❯")
			session.typeLine(`work mock-engine: {"type":"turn","busy_ms":60000,"reply":"unsaid"}`)
			return session
		}, "esc to interrupt"},
		{"folder-trust dialog", func(t *testing.T) *tui {
			fix := play(t, Scenario{BusyMS: intPtr(0)})
			if err := os.Mkdir(filepath.Join(fix.work, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal([]byte(readFile(t, fix.scenario)), &wire); err != nil {
				t.Fatal(err)
			}
			wire["trust_dialog"] = true
			content, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fix.scenario, content, 0o600); err != nil {
				t.Fatal(err)
			}
			return fix.startTUI("claude", claudeArgs("--session-id", fixtureSession), nil)
		}, "Yes, I trust this repository"},
	} {
		t.Run(row.name, func(t *testing.T) {
			session := row.open(t)
			session.see(row.shown)
			paints := func() int {
				session.out.mu.Lock()
				defer session.out.mu.Unlock()
				return strings.Count(session.out.buf.String(), clearScreen)
			}
			before := paints()
			if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
				t.Fatal(err)
			}
			testwait.Until(t, "the pane to paint again after the resize", func() (bool, string) {
				now := paints()
				return now > before, fmt.Sprintf("%d paints, %d before; frame:\n%s", now, before, session.out.frame())
			})
			session.see(row.shown)
		})
	}
}
