package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

const launcherWaitTimeout = 7 * 24 * time.Hour

// waitTyped runs a chat typed with no terminal in a tmux server of its own, says where, and returns the chat's
// exit status once it ends.
func waitTyped(
	ctx context.Context, verb string, verbs chatrouter.Verbs, request chatrouter.TypedRequest, stdout, stderr io.Writer,
) int {
	fail := func(format string, args ...any) int {
		fmt.Fprintf(stderr, verb+": "+format+"\n", args...)
		return 1
	}
	values, socket := verbs.Runtime.Paths, request.Terminal.Socket
	if err := os.MkdirAll(values.SIDDir, 0o700); err != nil {
		return fail("create status directory: %v", err)
	}
	waiter := &chatrouter.SeatWaiter{
		Start: "pfm-launch-start-" + socket, Done: "pfm-launch-done-" + socket,
		Status: filepath.Join(values.SIDDir, ".launch-status-"+socket),
	}
	defer func() {
		if err := os.Remove(waiter.Status); err != nil && !errors.Is(err, fs.ErrNotExist) {
			fail("remove status file %s: %v", waiter.Status, err)
		}
	}()
	request.Detached, request.Recipe.Waiter, request.Recipe.Tied = true, waiter, false
	if _, err := verbs.Typed(ctx, request); err != nil {
		return fail("%v", err)
	}
	server := pfmtmux.Socket{Dir: values.TmuxDir}
	ended := false
	defer func() {
		if !ended {
			_ = server.KillServer(ctx, socket)
		}
		state := fleetdb.OpenSharedState(ctx, values)
		if err := errors.Join(spawn.DeleteTmuxSeat(ctx, state, socket), state.Close()); err != nil {
			fail("remove ended tmux seat: %v", err)
		}
	}()
	if _, err := fmt.Fprintf(stdout, "pfm launch: %s %s\n", socket, socket); err != nil {
		return fail("print socket: %v", err)
	}
	waitCtx, cancelWait := context.WithTimeout(ctx, clock.Bound(launcherWaitTimeout))
	defer cancelWait()
	// One client releases the pane and then waits for done: tmux runs both in
	// one pass, so the wait is registered before the pane can signal. A done
	// signal sent before a separate waiter connected is dropped when the last
	// pane's exit tears the server down, and that waiter then hangs for good.
	output, waitErr := server.Command(
		waitCtx, socket, "wait-for", "-S", waiter.Start, ";", "wait-for", waiter.Done,
	).CombinedOutput()
	if waitCtx.Err() == context.DeadlineExceeded {
		return fail("launcher wait-for timeout after %s", launcherWaitTimeout)
	}
	// The durable status is authoritative once the bounded wait ended: a
	// server that exits as the pane closes fails the wait beside a valid
	// status, so the failure is reported only when the status cannot vouch
	// for the run; absent or invalid status never succeeds.
	code, err := readLaunchStatus(waiter.Status)
	if err != nil {
		if waitErr != nil {
			fail("release the chat's pane and wait for its status signal: %v: %s", waitErr,
				strings.TrimSpace(string(output)))
		}
		return fail("%v", err)
	}
	ended = true
	return code
}

// awaited is the shell line that runs argv once its waiter is there, and hands it the exit status.
func awaited(waiter chatrouter.SeatWaiter, argv []string, tmuxBinary, socketPath string) string {
	words := make([]string, len(argv))
	for index, word := range argv {
		words[index] = cmdparse.Quote(word)
	}
	tmux := "TMUX= " + cmdparse.Quote(tmuxBinary) + " -S " + cmdparse.Quote(socketPath) + " wait-for "
	return tmux + cmdparse.Quote(waiter.Start) + " || exit $?; " + strings.Join(words, " ") + "; rc=$?; umask 077; " +
		"printf '%s\\n' \"$rc\" > " + cmdparse.Quote(waiter.Status) + "; write_rc=$?; " +
		tmux + "-S " + cmdparse.Quote(waiter.Done) + "; signal_rc=$?; " +
		"if [ \"$write_rc\" -ne 0 ]; then exit \"$write_rc\"; fi; " +
		"if [ \"$signal_rc\" -ne 0 ]; then exit \"$signal_rc\"; fi; exit \"$rc\""
}

func readLaunchStatus(path string) (int, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("launcher status file missing: %w", err)
	}
	value := strings.TrimSpace(string(content))
	status, err := strconv.Atoi(value)
	if err != nil || status < 0 || status > 255 {
		return 0, fmt.Errorf("launcher status file invalid: parse=%v value=%q", err, value)
	}
	return status, nil
}
