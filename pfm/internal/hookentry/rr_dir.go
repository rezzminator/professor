package hookentry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

type rrDirHookInput struct {
	Cwd string `json:"cwd"`
}

// The three lines the rr agent prompt reads. One state, one wording: a found
// ledger, the fallback ledger, and a failed look are never the same sentence.
const (
	rrDirFound    = "RR-DIR: %s"
	rrDirFallback = "RR-DIR: %s (fallback: no .professor/ above %s)"
	rrDirError    = "RR-DIR-ERROR: %s"
)

// RRDir is the fail-open SubagentStart hook for the rr agents: it resolves
// the directory a research answer is saved into and hands it to the starting
// agent as additionalContext, so the agent never probes the filesystem for
// it. The directory is {root}/.professor/RR for the nearest ancestor of the
// spawn cwd holding a .professor directory other than the blueprint clone's
// own. With none, it is inside the project the chat runs in: the nearest
// ancestor holding a .git entry (cwd itself when none does), or
// {home}/.local/share/pfm/RR when that root is the home directory. The clone's
// ledger is never named for a chat outside the clone. It creates nothing and
// exits 0 on every path — a hook must never block a spawn — but a failed look
// is SAID, as an RR-DIR-ERROR line in the agent's context and on stderr,
// never rendered as a missing line.
func RRDir(input io.Reader, stdout, stderr io.Writer, home string) int {
	line, err := rrDirLine(input, home)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal rr-dir: %v\n", err)
		line = fmt.Sprintf(rrDirError, err)
	}
	response := map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": subagentStartEvent, "additionalContext": line,
	}}
	if err := json.NewEncoder(stdout).Encode(response); err != nil {
		fmt.Fprintf(stderr, "pfm internal rr-dir: write hook response (fail-open): %v\n", err)
	}
	return 0
}

// RRDirEntry is `pfm internal rr-dir`: RRDir under the environment's home, an
// unreadable one said on stderr and passed on as empty.
func RRDirEntry(input io.Reader, stdout, stderr io.Writer, env paths.Env) int {
	home, err := env.Home()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal rr-dir: resolve home directory: %v\n", err)
		home = ""
	}
	return RRDir(input, stdout, stderr, home)
}

func rrDirLine(input io.Reader, home string) (string, error) {
	raw, err := io.ReadAll(input)
	if err != nil {
		return "", fmt.Errorf("read hook payload: %w", err)
	}
	var hook rrDirHookInput
	if err := json.Unmarshal(raw, &hook); err != nil {
		return "", fmt.Errorf("decode hook payload: %w", err)
	}
	// Claude runs the hook in the session's directory: a relative or absent
	// cwd resolves against the hook's own working directory.
	cwd, err := filepath.Abs(hook.Cwd)
	if err != nil {
		return "", fmt.Errorf("resolve hook payload cwd %q: %w", hook.Cwd, err)
	}
	// The blueprint clone conventionally lives at {home}/.professor — a
	// directory NAMED like a ledger that is not one: {clone}/RR is the clone's
	// repo root. Resolved up front so the walk can step over it; a clone that
	// cannot be resolved only means the walk skips nothing.
	clone, cloneErr := "", error(nil)
	if home == "" {
		cloneErr = fmt.Errorf("no home directory to resolve the blueprint clone from")
	} else {
		clone, cloneErr = paths.GlobalSourceRepo(home)
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		ledger := filepath.Join(dir, ".professor")
		info, err := os.Stat(ledger)
		switch {
		case err == nil && info.IsDir() && cloneErr == nil && ledger == clone:
		case err == nil && info.IsDir():
			return fmt.Sprintf(rrDirFound, filepath.Join(ledger, "RR")), nil
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("inspect %s: %w", ledger, err)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	root, err := rrDirProjectRoot(cwd)
	if err != nil {
		return "", err
	}
	ledger := filepath.Join(root, ".professor", "RR")
	if home != "" && root == filepath.Clean(home) {
		ledger = paths.HomeRRPath(home)
	}
	return fmt.Sprintf(rrDirFallback, ledger, cwd), nil
}

// rrDirProjectRoot is the nearest ancestor of cwd, cwd included, holding a
// .git entry (a directory, or the file of a linked worktree); cwd itself when
// none does.
func rrDirProjectRoot(cwd string) (string, error) {
	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("inspect %s: %w", filepath.Join(dir, ".git"), err)
		}
		if dir == filepath.Dir(dir) {
			return cwd, nil
		}
	}
}
