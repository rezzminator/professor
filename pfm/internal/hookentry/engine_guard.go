package hookentry

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

type engineGuardHookInput struct {
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Command string `json:"command"`
		Workdir string `json:"workdir"`
	} `json:"tool_input"`
	Cwd string `json:"cwd"`
}

const (
	engineGuardFlag = "--engine"
	// bashShell is the shell's program, and OpenCode's name for its shell tool.
	bashShell = "bash"
)

// engineGuardShells is the shell tool each engine names in its hook payload,
// the one tool the guard judges: Codex sends Bash, OpenCode's plugin bash.
var engineGuardShells = map[pfmengine.ID]string{pfmengine.Codex: bashTool, pfmengine.OpenCode: bashShell}

const engineGuardGitBan = "Codex and OpenCode never write git: only Claude does. Git reads (status, log, diff," +
	" show, blame, ls-files) stay open; return the change to the user."

var (
	// engineGuardGitReads are the git subcommands that only read: git-guard's
	// allowlist, Claude's and the engines' alike, beside the subcommands
	// gitGuardBlocks judges by mode.
	engineGuardGitReads = strings.Fields("status log diff show blame annotate ls-files ls-tree ls-remote rev-parse" +
		" rev-list cat-file grep describe shortlog merge-base for-each-ref name-rev show-ref show-branch" +
		" check-ignore check-attr check-ref-format var help version whatchanged diff-tree diff-files diff-index" +
		" range-diff count-objects verify-commit verify-tag cherry request-pull")
	// engineGuardGitReflogReads are git reflog's reading forms.
	engineGuardGitReflogReads = []string{"", gitGuardVerbShow, "exists"}
)

// EngineGuard is the PreToolUse hook of a Codex or OpenCode chat: it denies
// every git write of a shell command (engineGuardGit: no gitter, no stash but
// list and show, the worktree script a Codex main chat's alone). Only Claude,
// under git-guard, writes git. A read or decode failure and a parser error are
// fail-open to stderr, as on Claude.
func EngineGuard(args []string, input io.Reader, stdout, stderr io.Writer) int {
	return EngineGuardWith(args, input, stdout, stderr, nil)
}

// EngineGuardWith is EngineGuard with the runner of the guard's git reads; nil is the real one.
func EngineGuardWith(args []string, input io.Reader, stdout, stderr io.Writer, git deps.Runner) int {
	id, err := engineGuardEngine(args)
	if err != nil {
		fmt.Fprintf(
			stderr,
			"pfm internal engine-guard: %v\nusage: pfm internal engine-guard %s codex|opencode\n",
			err, engineGuardFlag,
		)
		return 2
	}
	hook, raw, ok := readHookPayload[engineGuardHookInput]("pfm internal engine-guard", input, stderr, true)
	if !ok || hook.ToolName != engineGuardShells[id] {
		return 0
	}
	cwd := hook.Cwd
	if !filepath.IsAbs(cwd) {
		cwd = ""
	}
	if hook.ToolInput.Workdir != "" {
		cwd = gitGuardJoin(cwd, hook.ToolInput.Workdir)
	}
	reason := engineGuardGit(id, raw, hook.ToolInput.Command, cwd, stderr, git)
	if reason == "" {
		return 0
	}
	return writeDeny("pfm internal engine-guard", stdout, stderr, reason)
}

// engineGuardEngine reads `--engine codex|opencode`, the only engines the
// guard judges.
func engineGuardEngine(args []string) (pfmengine.ID, error) {
	if len(args) != 2 || args[0] != engineGuardFlag {
		return "", fmt.Errorf("want %s codex|opencode, got %q", engineGuardFlag, args)
	}
	id, err := pfmengine.Parse(args[1])
	if err != nil {
		return "", err
	}
	if _, ok := engineGuardShells[id]; !ok {
		return "", fmt.Errorf("engine %q has no engine guard (codex or opencode)", args[1])
	}
	return id, nil
}
