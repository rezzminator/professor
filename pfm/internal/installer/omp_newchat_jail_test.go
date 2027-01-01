//go:build jail

package installer

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func ompClonePlugin(t *testing.T, name string) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", "plugins", name, "plugins", name))
	must(t, err)
	return root
}

// Both the shipped composer setting and /handoff depend on what the installed plugins export.
func TestOMPHandoffCarriesTheWorkOver(t *testing.T) {
	t.Run("composer shape", checkOMPShippedComposerShape)
	t.Run("opens the new chat", checkOMPStagedNewchat)
}

// The staged professor plugin runs /handoff against the staged handoff-compaction loader.
func checkOMPStagedNewchat(t *testing.T) {
	host := newOMPPluginHost(t, "agent")
	writeOMPPluginSeat(t, host.options.PrimaryConfigDir, map[string]string{
		"professor":          ompClonePlugin(t, "professor"),
		"handoff-compaction": ompClonePlugin(t, "handoff-compaction"),
	}, map[string]bool{"professor": true, "handoff-compaction": true})
	host.install()
	hooks, err := filepath.Abs(filepath.Join("testdata", "ts-resolve.mjs"))
	must(t, err)
	command := exec.CommandContext(t.Context(), "node", "--experimental-strip-types", "--import", hooks, "--test",
		filepath.Join("testdata", "omp-newchat.test.mjs"))
	command.Env = append(os.Environ(), "OMP_EXTENSIONS="+host.extensions[0], "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}

func checkOMPShippedComposerShape(t *testing.T) {
	var shape string
	must(t, json.Unmarshal(ompSettingsShipped().Settings["composer.shape"].Value, &shape))
	source := readFixture(t, filepath.Join(ompClonePlugin(t, "professor"), "omp", "ui.ts"))
	if shape == "" || !strings.Contains(source, `PROMPT_SHAPE = "`+shape+`"`) {
		t.Fatalf("the professor plugin registers no prompt named %q", shape)
	}
}
