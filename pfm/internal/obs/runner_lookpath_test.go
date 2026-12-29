package obs

import (
	"errors"
	"log/slog"
	"os/exec"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// A resolved path is INFO; a miss is WARN, an answer and no failure of the
// door; a search of another PATH is one record.
func TestRunnerLookPathRecordsHitAndMiss(t *testing.T) {
	_, recorder := Test(t)
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("tmux", "/usr/bin/tmux", nil)
	runner := Runner(fake)
	if path, err := runner.LookPath("tmux"); err != nil || path != "/usr/bin/tmux" {
		t.Fatalf("LookPath = %q, %v", path, err)
	}
	if _, err := runner.LookPath("absent"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("miss error changed: %v", err)
	}
	fake.ScriptLookPath("/opt/bin/bash", "/opt/bin/bash", nil)
	if path, err := deps.LookPathIn(runner, "bash", "/usr/bin:/opt/bin"); err != nil || path != "/opt/bin/bash" {
		t.Fatalf("LookPathIn = %q, %v", path, err)
	}
	held := records(t, recorder, 3)
	wantRecord(t, held[0], "runner.lookpath", slog.LevelInfo, fields{"argv": "tmux", "path": "/usr/bin/tmux"})
	wantRecord(t, held[1], "runner.lookpath", slog.LevelWarn, fields{FieldDur: logged})
	wantRecord(t, held[2], "runner.lookpath", slog.LevelInfo, fields{"argv": "bash", "path": "/opt/bin/bash"})
}
