package hookentry

import (
	"errors"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// EngineExec is `pfm internal engine-exec -- {engine} [arguments]`, the re-entry a generated engine
// shell line makes when an engine account is active (engineaccount.ShellWords): it resolves the
// engine on PATH and execs it through the account door with the environment the line built. A
// pfm Claude launcher shim is pfm itself, never the engine: it execs as it is, and the launcher
// passes the door at its own exec of the real Claude.
func EngineExec(args, environ []string, stderr io.Writer, runner deps.Runner) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: pfm internal engine-exec -- {engine} [arguments]")
		return 2
	}
	if runner == nil {
		runner = deps.RealRunner{}
	}
	path, err := obs.Runner(runner).LookPath(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal engine-exec: find %s: %v\n", args[0], err)
		return 127
	}
	if err := execEngine(path, append([]string{path}, args[1:]...), environ); err != nil {
		fmt.Fprintf(stderr, "pfm internal engine-exec: exec %s: %v\n", path, err)
		return 126
	}
	return 0
}

// refusedStatus is a failed engine exec's exit status: 126 when the account door refused it (an
// engineAccount pfm cannot use), else failed, the route's own status.
func refusedStatus(err error, failed int) int {
	if errors.Is(err, engineaccount.ErrRefused) {
		return 126
	}
	return failed
}

// execEngine replaces this process with the engine binary through the account door.
func execEngine(binary string, argv, env []string) error {
	path, words, err := gather.WrapEngineStart(binary, argv, env)
	if err != nil {
		return err
	}
	return LaunchExec(path, words, env)
}
