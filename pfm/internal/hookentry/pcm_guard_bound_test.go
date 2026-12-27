package hookentry

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuardReadingIsBounded: a script that runs itself is judged once in each state, a call whose scripts
// differ without end stops at the bound, and each guard answers as for code it cannot read. Every fixture
// is finite without the bound (at most 8^5 short programs), so a regression fails here and eats nothing.
func TestGuardReadingIsBounded(t *testing.T) {
	f := engineGuardFixture(t)
	self := func(name string, lines ...string) string {
		path := filepath.Join(f.project, name)
		body := strings.ReplaceAll(strings.Join(lines, "\n")+"\n", "SELF", path)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return "bash " + path
	}
	fileDeny := "engine-guard blocked a write to " + filepath.Join(f.project, "AGENTS.md") + ". " + engineGuardFileBan
	grows := []string{`bash SELF "$1a"`, `bash SELF "$1b"`, `bash SELF "$1c"`, `bash SELF "$1d"`}
	mention := "echo AGENTS.md" // a script left unread is refused for it
	for _, row := range []struct{ name, command, want string }{
		{"a script running itself", self("again.sh", mention, "bash SELF", "bash SELF"), ""},
		{"itself, then a write", self("again-bad.sh", "bash SELF", "bash SELF", "echo y > AGENTS.md"), fileDeny},
		{"itself from each directory it enters", self("moves.sh", mention, "cd /srv/a", "bash SELF"), ""},
		{"itself with one more argument state", self("arg.sh", mention, "bash SELF x", "bash SELF x"), ""},
		{"arguments growing at each run", self("grows.sh", grows...), engineGuardOverrun},
		{
			"past the bound, a write already read",
			self("grows-bad.sh", append([]string{"echo y > AGENTS.md"}, grows...)...),
			fileDeny + "\n" + engineGuardOverrun,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			for _, engine := range []string{"codex", "opencode"} {
				requireEngineGuard(t, engine, engineGuardShellCall(engine, row.command, f.project), row.want)
			}
		})
	}
	// Claude's guard reads no script file, but shell heredocs nest in one command: each level is judged in
	// every directory the last one entered.
	nested := "echo y > notes.md\n"
	for level := range 5 {
		end := "E" + string(rune('0'+level))
		run := "bash <<" + end + "\n" + nested + end + "\n"
		nested = "cd a" + end + "\ncd b" + end + "\ncd c" + end + "\n" + run
	}
	if _, stdout, stderr := runPcmGuard(pcmGuardBash(t, nested, f.project, "")); stdout != "" || stderr != "" {
		t.Errorf("nested heredocs naming no prompt file: stdout=%q stderr=%q, want silence", stdout, stderr)
	}
	_, stdout, _ := runPcmGuard(pcmGuardBash(t, nested+"echo CLAUDE.md\n", f.project, ""))
	if reason := gitGuardDenyReason(t, stdout); reason != pcmGuardUnreadable {
		t.Errorf("nested heredocs naming a prompt file: reason=%q, want %q", reason, pcmGuardUnreadable)
	}
}

// TestJudgeWithin: a judgment past the guard's deadline is a denial, never an allow.
func TestJudgeWithin(t *testing.T) {
	if got := judgeWithin(context.Background(), func() string { return "why" }); got != "why" {
		t.Errorf("finished judge: %q, want its reason", got)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	got := judgeWithin(ended, func() string { <-hold; return "" })
	if got != engineGuardOverrun {
		t.Errorf("judge past its deadline: %q, want %q", got, engineGuardOverrun)
	}
}

// TestEngineGuardReadUpTo: a file holding more than it was charged for by now is not read on.
func TestEngineGuardReadUpTo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sh")
	if err := os.WriteFile(path, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := engineGuardReadUpTo(path, 3); err != nil || string(raw) != "abc" {
		t.Errorf("at the size: %q, %v", raw, err)
	}
	if _, err := engineGuardReadUpTo(path, 2); err == nil {
		t.Error("a file one byte past the size was read")
	}
}
