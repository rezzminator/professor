package mockengine

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const fixtureOMPSession = "0199a000-0000-7000-8000-00000000f001"

var ompShapes = PaneShapes{Compacted: "FIXTURE compacted", Composer: "FIXTURE-OMP-PROMPT"}

func (fix *fixture) ompRoot() string { return filepath.Join(fix.home, ".omp", "agent") }

func (fix *fixture) ompFile(id string) string {
	fix.t.Helper()
	path, err := transcript.FindOMPSession([]string{fix.ompRoot()}, id)
	if err != nil || path == "" {
		fix.t.Fatalf("omp session %s: file %q, %v", id, path, err)
	}
	return path
}

// ompSays is the session's active branch as pfm reads it, one line per entry.
func (fix *fixture) ompSays(id string) string {
	fix.t.Helper()
	entries, err := transcript.All(context.Background(), fix.ompFile(id), string(pfmengine.OMP))
	if err != nil {
		fix.t.Fatal(err)
	}
	lines := make([]string, len(entries))
	for at, entry := range entries {
		lines[at] = transcript.Condensed(entry)
	}
	return strings.Join(lines, "\n")
}

func TestOMPRefusesWhatItDoesNotPlay(t *testing.T) {
	for _, row := range []struct {
		args     []string
		scenario Scenario
		want     string
	}{
		{
			nil, Scenario{}, "omp pane shapes are unpinned but for the busy row; supply pane.compacted and " +
				"pane.composer in the scenario (have compacted=\"\" composer=\"\")",
		},
		{
			[]string{"--mode", "rpc"},
			Scenario{},
			"omp --mode rpc is unpinned in this mock; it is refused, not guessed",
		},
		{
			[]string{"-p", "--no-session", "x"},
			Scenario{},
			"omp --no-session is unpinned in this mock; it is refused, not guessed",
		},
		{[]string{"-p", "x"}, Scenario{Steps: []Step{{Type: StepMCP, Server: "chat"}}}, "omp -p plays no mcp step"},
	} {
		fix := play(t, row.scenario)
		code, stdout, stderr := runOnce(fix, "omp", row.args, "")
		if code != ExitUnpinned || stdout != "" || stderr != "mock-engine: "+row.want+"\n" {
			t.Errorf("omp %v: exit %d stdout %q stderr %q; want %d, %q", row.args, code, stdout, stderr,
				ExitUnpinned, row.want)
		}
	}
}
