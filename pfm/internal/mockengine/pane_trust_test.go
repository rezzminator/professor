package mockengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// TestPaneClaudeTrustDialog pins the mock's folder-trust dialog, asked for by
// its scenario wire key: it is the frame internal/engine reads as the dialog,
// 1 boots on to the composer, and every key that answers "No, exit" ends the
// engine with status 1.
func TestPaneClaudeTrustDialog(t *testing.T) {
	for _, test := range []struct {
		name     string
		key      string
		wantExit int
		boots    bool
		// gitRepo starts the pane in a git repository, whose dialog is the newer one.
		gitRepo bool
		// down moves the cursor to the confirm row, seen there, before key.
		down bool
	}{
		{name: "1 trusts the folder", key: "1", boots: true},
		{name: "a repository: Down and Enter trust it", key: "\r", down: true, boots: true, gitRepo: true},
		{name: "a repository: Enter takes the default No, exit", key: "\r", wantExit: 1, gitRepo: true},
		{name: "a repository: Escape cancels", key: "\x1b", wantExit: 1, gitRepo: true},
		{name: "a repository: Escape cancels on the confirm row", key: "\x1b", down: true, wantExit: 1, gitRepo: true},
		{name: "a repository: 1 answers nothing", key: "1\r", wantExit: 1, gitRepo: true},
		{name: "a repository: 2 answers nothing", key: "2\x1b[B\r", boots: true, gitRepo: true},
		{name: "Enter takes the default No, exit", key: "\r", wantExit: 1},
		{name: "Escape cancels", key: "\x1b", wantExit: 1},
		{name: "2 is No, exit", key: "2", wantExit: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			fix := play(t, Scenario{BusyMS: intPtr(0)})
			var wire map[string]any
			if err := json.Unmarshal([]byte(readFile(t, fix.scenario)), &wire); err != nil {
				t.Fatal(err)
			}
			wire["trust_dialog"] = true
			row := "Yes, I trust this folder"
			if test.gitRepo {
				row = "Yes, I trust this repository"
				if err := os.Mkdir(filepath.Join(fix.work, ".git"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			content, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(fix.scenario, content, 0o600); err != nil {
				t.Fatal(err)
			}
			session := fix.startTUI("claude", claudeArgs("--session-id", fixtureSession), nil)
			session.waitFrame("folder-trust dialog", func(frame string) bool {
				return pfmengine.ClaudeTrustDialog(frame) && strings.Contains(frame, fix.work) &&
					strings.Contains(frame, row)
			})
			if test.down {
				session.typeRaw("\x1b[B")
				session.waitFrame("the cursor on the confirm row", func(frame string) bool {
					return strings.Contains(frame, "❯ "+row)
				})
			}
			session.typeRaw(test.key)
			if test.boots {
				session.waitFrame("composer after trusting", func(frame string) bool {
					return strings.Contains(frame, "❯") && !pfmengine.ClaudeTrustDialog(frame)
				})
				// A stashed draft comes back to the composer on the /exit submit; the
				// frame the engine leaves behind draws no composer at all.
				session.typeRaw("parked")
				session.see("❯ parked")
				session.typeRaw("\x13")
				session.typeLine("/exit")
			}
			session.wantExit(test.wantExit)
			if frame := session.out.frame(); test.boots && strings.Contains(frame, "❯") {
				t.Fatalf("the frame left after /exit still draws a composer:\n%s", frame)
			}
		})
	}
}
