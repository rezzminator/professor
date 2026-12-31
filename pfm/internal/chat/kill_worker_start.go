package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// endWorkerRunner runs the shell that starts the end worker; tests script it.
var endWorkerRunner deps.Runner = deps.RealRunner{}

// endWorkerBirth starts the command after it in the background of its shell, which then ends.
const endWorkerBirth = `[ -x "$1" ] || exit 126; "$@" &`

// ErrPaneHungUp: the closing pane hung up the shell that starts the end worker before it had left the pane's
// session, so no worker runs and no end is on record.
var ErrPaneHungUp = errors.New("the closing pane hung up the end worker's start")

// hungUp reports whether err is the end of a process a hangup killed.
func hungUp(err error) bool {
	var ended interface{ Sys() any } // *exec.ExitError
	if !errors.As(err, &ended) {
		return false
	}
	status, ok := ended.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGHUP
}

// startEndWorker starts argv, the end worker, and returns nil only once it runs where a closing pane cannot
// reach it. Herdr closes a pane by hanging up every process of its session. A worker forked by this process is
// one of them until it has a session of its own, and hung up before that it still reads as started. So a shell
// leading its own session forks the worker, which is then never in the pane's; a shell hung up says so by its
// exit (ErrPaneHungUp).
func startEndWorker(argv []string, log *os.File) error {
	shell, err := obs.Runner(endWorkerRunner).Start(
		context.Background(),
		append([]string{"/bin/sh", "-c", endWorkerBirth, "sh"}, argv...),
		deps.StartOptions{Setsid: true, Env: herdr.StripReporter(os.Environ()), Stdout: log, Stderr: log},
	)
	if err == nil {
		err = shell.Wait()
	}
	if hungUp(err) {
		err = errors.Join(ErrPaneHungUp, err)
	}
	if err != nil {
		return fmt.Errorf("start native end worker: %w", err)
	}
	return nil
}
