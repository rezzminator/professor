//go:build jail

package mockengine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A Codex chat with crosschat runs its server for as long as it lives, and `codex queue` puts a prompt in it.
func TestCodexRunsCrosschatsServerAndTakesQueuedPrompts(t *testing.T) {
	fix := newFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ended := filepath.Join(fix.root, "ended")
	writeFile(
		t,
		filepath.Join(fix.codexHome, "config.toml"),
		"[mcp_servers.crosschat]\ncommand = \"sh\"\nargs = [\"-c\", "+
			strconv.Quote(`"$1" `+verbsStdioProfessorArg+`; : > "$2"`)+", \"server\", "+strconv.Quote(executable)+", "+
			strconv.Quote(ended)+"]\n",
	)
	fix.write(Scenario{
		SessionID: fixtureSession, Plugins: map[string]string{crosschatPlugin: fix.root},
		Pane: PaneShapes{Busy: "Working", Compacted: "Compacted"}, Steps: []Step{{Type: StepTurn, Reply: "violet"}},
	})
	session := fix.startTUI("codex", nil, nil)
	session.see("›")
	queue := func(thread string) (string, error) {
		out, err := exec.CommandContext(t.Context(), filepath.Join(fix.bin, "codex"),
			"queue", "--thread="+thread, "--message=a=b from outside").CombinedOutput()
		return string(out), err
	}
	if out, err := queue(fixtureSession); err != nil {
		t.Fatalf("codex queue: %v: %s", err, out)
	}
	session.see("> a=b from outside", "⏺ violet")
	if out, err := queue("elsewhere"); err == nil || !strings.Contains(out, "no running thread elsewhere") {
		t.Errorf("codex queue on an unknown thread: err %v, output %q", err, out)
	}
	session.quit()
	waitFile(t, ended, func(string) bool { return true })
	if out, err := queue(fixtureSession); err == nil {
		t.Errorf("codex queue reached a chat that ended: %s", out)
	}
}
