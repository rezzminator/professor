package mockengine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

func TestOMPPrintWritesTheFilePfmReads(t *testing.T) {
	fix := play(t, Scenario{Steps: []Step{
		{Type: StepToolCall, Tool: "bash", Input: json.RawMessage(`{"command":"true"}`)},
		{Type: StepTurn, Reply: "bounded", Tokens: &Tokens{Input: 120, Output: 30}},
		{Type: StepTurn, Reply: "again"},
		{Type: StepTurn, Reply: "forked"},
	}})
	args := []string{"-p", "--session-id", fixtureOMPSession, "--model", "acme/moon-1", "--thinking", "high"}
	code, stdout, stderr := runOnce(fix, "omp", append(args, "--", "prove", "the bound"), "")
	if code != 0 || stdout != "bounded\n" || stderr != "" {
		t.Fatalf("omp -p: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
	path := fix.ompFile(fixtureOMPSession)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if slot := strings.IndexByte(string(content), '\n') + 1; slot != ompSlotBytes {
		t.Errorf("title slot is %d bytes, want %d", slot, ompSlotBytes)
	}
	head, err := transcript.ReadOMPHead(path)
	if err != nil || head.ID != fixtureOMPSession || head.Title != "prove the bound" || head.UserTitle {
		t.Errorf("head = %+v, %v", head, err)
	}
	if model, effort, err := transcript.OMPTier(path); model != "acme/moon-1" || effort != "high" || err != nil {
		t.Errorf("tier = %q %q %v", model, effort, err)
	}
	const first = "U prove the bound\nT bash|{\"command\":\"true\"}\nA bounded"
	if got := fix.ompSays(fixtureOMPSession); got != first {
		t.Errorf("session says %q, want %q", got, first)
	}
	if code, _, stderr := runOnce(fix, "omp", []string{"-p", "--resume", "0199a000", "more"}, ""); code != 0 {
		t.Fatalf("resume: exit %d %q", code, stderr)
	}
	const second = first + "\nU more\nA again"
	if got := fix.ompSays(fixtureOMPSession); got != second {
		t.Errorf("resumed session says %q, want %q", got, second)
	}
	fix.write(Scenario{SessionID: "0199b000-0000-7000-8000-00000000f002", Reply: "forked"})
	if code, _, stderr := runOnce(fix, "omp", []string{"-p", "--fork", fixtureOMPSession, "aside"}, ""); code != 0 {
		t.Fatalf("fork: exit %d %q", code, stderr)
	}
	if got := fix.ompSays("0199b000-0000-7000-8000-00000000f002"); got != second+"\nU aside\nA forked" {
		t.Errorf("fork says %q", got)
	}
	if got := fix.ompSays(fixtureOMPSession); got != second {
		t.Errorf("the fork changed its source: %q", got)
	}
	if code, _, stderr := runOnce(fix, "omp", []string{"-p", "--resume", "ffff", "x"}, ""); code != ExitUsage ||
		stderr != "mock-engine: no omp session ffff\n" {
		t.Errorf("unknown session: exit %d %q", code, stderr)
	}
}

func TestOMPProjectDirIsRelativeToHomeThenTemp(t *testing.T) {
	home, temp := t.TempDir(), t.TempDir()
	env := map[string]string{"HOME": home, "TMPDIR": temp}
	proc := &process{env: func(name string) string { return env[name] }}
	if err := os.MkdirAll(filepath.Join(home, "work", "garden"), 0o700); err != nil {
		t.Fatal(err)
	}
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ cwd, want string }{
		{home, "-"},
		{filepath.Join(home, "work", "garden"), "-work-garden"},
		{temp, "-tmp-"},
		{elsewhere, "-" + strings.ReplaceAll(elsewhere, "/", "-") + "--"},
	} {
		if got := ompProjectDir(proc, row.cwd); got != row.want {
			t.Errorf("ompProjectDir(%s) = %q, want %q", row.cwd, got, row.want)
		}
	}
	delete(env, "TMPDIR")
	if got := ompProjectDir(proc, paths.SystemTempDir()); got != "-tmp-" {
		t.Errorf("without TMPDIR the system temp directory is %q, want -tmp-", got)
	}
}
