package cachedline

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// maxInput is how much of a payload is read.
const maxInput = 1 << 20

// unserved is the input of a tick init read and could not answer.
var unserved io.Reader

// init answers a status line tick and ends the process, before the packages
// after this one start. The answer is the one the ordinary command gives; it
// leaves no command record in the activity log, which would open that log.
func init() {
	if !slices.Equal(os.Args[min(1, len(os.Args)):], []string{"internal", "statusline"}) {
		return
	}
	raw, served := tick(os.Stdin, os.Stdout, os.Stderr, paths.OSEnv{}, clock.Real.Now())
	if served {
		os.Exit(0)
	}
	unserved = io.MultiReader(bytes.NewReader(raw), os.Stdin)
}

// Stdin is the input of `pfm internal statusline`: this process's stdin, whole
// also when init read it and left the tick to the ordinary command.
func Stdin() io.Reader {
	if unserved != nil {
		return unserved
	}
	return os.Stdin
}

// tick prints the cached line of the chat stdin names. It answers only a tick
// that needs nothing but that: served=false, with the input read so far, hands
// every other tick (no key, no worker, no line, a failed render, a changed model
// or effort, a prune due, any failure) to the ordinary command, which meets the
// same state, does what it asks for and tells it.
func tick(stdin io.Reader, stdout, stderr io.Writer, env paths.Env, now time.Time) (raw []byte, served bool) {
	raw, err := io.ReadAll(io.LimitReader(stdin, maxInput))
	if err != nil {
		return raw, false
	}
	line, ok := heldLine(raw, env, now)
	if !ok {
		return raw, false
	}
	if _, err := io.WriteString(stdout, line); err != nil {
		fmt.Fprintf(stderr, "pfm statusline: write output (fail-open): %v\n", err)
	}
	return raw, true
}

// heldLine saves raw as its chat's newest input and is the line the chat's
// running worker cached; ok=false when the tick needs more.
func heldLine(raw []byte, env paths.Env, now time.Time) (output string, ok bool) {
	key := Key(raw, env)
	if key == "" || !recorded(raw, env) {
		return "", false
	}
	dir, err := Dir(paths.TempBase(env.Get(paths.EnvHome)))
	if err != nil {
		return "", false
	}
	if due, err := PruneDue(dir, now); err != nil || due {
		return "", false
	}
	files := FilesOf(dir, key)
	if err := files.WriteInput(raw); err != nil {
		return "", false
	}
	if runs, err := files.WorkerRuns(); err != nil || !runs {
		return "", false
	}
	line, found, err := files.ReadLine()
	return line.Output, err == nil && found && line.Error == ""
}

// recorded reports whether the session's record already says what raw says.
func recorded(raw []byte, env paths.Env) bool {
	sessionID, record := SessionOf(raw)
	if sessionID == "" {
		return true // nothing to record
	}
	want, err := record.Encoded()
	if err != nil {
		return false
	}
	held, err := os.ReadFile(SessionRecordPath(paths.SIDDirFrom(env), sessionID))
	return err == nil && bytes.Equal(held, want)
}
