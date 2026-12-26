//go:build jail

package doctor

import (
	"context"
	"os/exec"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestTmuxTitlesDoctorReportsStringDriftAsDivergent(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	// A private TMUX_TMPDIR: the fixed socket name can then meet no other server.
	root, socket := t.TempDir(), "titles-doctor"
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", root)
	tmux := func(args ...string) ([]byte, error) {
		return exec.Command("tmux", append([]string{"-L", socket}, args...)...).CombinedOutput()
	}
	if output, err := tmux("-f", "/dev/null", "new-session", "-d", "-s", "fixture", "cat"); err != nil {
		t.Fatalf("start tmux fixture: %v: %s", err, output)
	}
	t.Cleanup(func() { _, _ = tmux("kill-server") })
	for option, value := range map[string]string{"set-titles": "on", "set-titles-string": "custom-host-title"} {
		if output, err := tmux("set-option", "-g", option, value); err != nil {
			t.Fatalf("%s: %v: %s", option, err, output)
		}
	}
	state, detail := readTmuxTitlesState(
		context.Background(),
		gather.TmuxProbe{Binary: "tmux", TmuxTmpDir: root},
		socket,
		true,
	)
	if state != titlesDivergent ||
		detail != "set-titles on; set-titles-string \"custom-host-title\"; expected set-titles on and set-titles-string \"⬢ #{?#{m:cc-*,#{session_name}},#{s/^[^ ]* //:pane_title},#{window_name}}\"" {
		t.Fatalf("state=%q detail=%q, want divergent with actual and expected strings", state, detail)
	}
}
