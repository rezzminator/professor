package obs

import (
	"errors"
	"log/slog"
	"os/exec"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// TestRunnerLookPathRecordsHitAndMiss: a resolved path is INFO with the
// path; a miss is WARN with err — a missing optional binary is an answer,
// not a failure of the door; a search of another PATH is one record.
func TestRunnerLookPathRecordsHitAndMiss(t *testing.T) {
	ctx, recorder := Test(t)
	_ = ctx
	fake := &deps.FakeRunner{}
	fake.ScriptLookPath("tmux", "/usr/bin/tmux", nil)
	runner := Runner(fake)
	if path, err := runner.LookPath("tmux"); err != nil || path != "/usr/bin/tmux" {
		t.Fatalf("LookPath = %q, %v", path, err)
	}
	if _, err := runner.LookPath("absent"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("miss error changed: %v", err)
	}
	// A search of another PATH is one lookup: one INFO record, no WARN for the folder lacking it.
	fake.ScriptLookPath("/opt/bin/bash", "/opt/bin/bash", nil)
	if path, err := deps.LookPathIn(runner, "bash", "/usr/bin:/opt/bin"); err != nil || path != "/opt/bin/bash" {
		t.Fatalf("LookPathIn = %q, %v", path, err)
	}
	records := recorder.Records()
	if len(records) != 3 {
		t.Fatalf("records = %d, want 3: %s", len(records), recorder.Raw())
	}
	if records[2].Message != "runner.lookpath" || records[2].Level != slog.LevelInfo.String() {
		t.Fatalf("search record = %s %s", records[2].Message, records[2].Level)
	}
	requireField(t, records[2], "argv", "bash")
	requireField(t, records[2], "path", "/opt/bin/bash")
	if records[0].Message != "runner.lookpath" || records[0].Level != slog.LevelInfo.String() {
		t.Fatalf("hit record = %s %s", records[0].Message, records[0].Level)
	}
	requireField(t, records[0], "argv", "tmux")
	requireField(t, records[0], "path", "/usr/bin/tmux")
	if records[1].Level != slog.LevelWarn.String() {
		t.Fatalf("miss level = %s, want WARN", records[1].Level)
	}
	requireDur(t, records[1])
}
