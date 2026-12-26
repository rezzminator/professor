package chat

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// beforeDispatchKey holds what an open finishes before its dispatch.
type beforeDispatchKey struct{}

// BeforeDispatch is ctx whose open runs finish once the chat is open, before
// the dispatch that on a terminal execs and never returns.
func BeforeDispatch(ctx context.Context, finish func()) context.Context {
	return context.WithValue(ctx, beforeDispatchKey{}, finish)
}

// FinishBeforeDispatch runs what BeforeDispatch holds in ctx.
func FinishBeforeDispatch(ctx context.Context) {
	if finish, held := ctx.Value(beforeDispatchKey{}).(func()); held {
		finish()
	}
}

// OpenRow dispatches the action for a Claude daemon agent's or a booting seat's row, the two kinds crosschat has
// no terminal to show: an agent runs in Claude's own daemon, and a booting seat has reported no chat yet.
func OpenRow(
	ctx context.Context,
	row compose.Row,
	primary int,
	cache1H bool,
	stdout, stderr io.Writer,
	runtime *config.Runtime,
) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return spawn.FailureCode(err)
	}
	effective, err := config.RuntimeOrDefault(runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return 1
	}
	line, relocated, err := RowLine(ctx, row, primary, cache1H, stderr, effective)
	if err != nil {
		return fail(err)
	}
	if relocated != "" {
		// Held for Enter: the attach Dispatch execs next covers the terminal.
		launchnotice.Hold(stderr, "pfm chat open", []string{relocated})
	}
	markSchedulesSeen(ctx, effective.Paths, &row, stderr)
	FinishBeforeDispatch(ctx)
	if err := action.Dispatch(stdout, line); err != nil {
		fmt.Fprintf(stderr, "pfm chat open: execute action: %v\n", err)
		return spawn.FailureCode(err)
	}
	return 0
}

// newOpenExecutor is action.New, the one executor constructor. It is a package var solely so this package's
// jailed tests can swap the tmux and process effects — production never assigns it.
var newOpenExecutor = action.New

// RowLine is the shell line that opens such a row in the person's terminal, once every other pane holding an agent
// is closed; relocated tells of a directory that is gone, whose place another took.
func RowLine(
	ctx context.Context, row compose.Row, primary int, cache1H bool, stderr io.Writer, runtime config.Runtime,
) (line, relocated string, err error) {
	row.CWD, relocated = launchnotice.Relocate(row.CWD, runtime.Paths.Home)
	executor, err := newOpenExecutor(action.Dependencies{Stderr: stderr})
	if err != nil {
		return "", "", err
	}
	line, err = executor.Open(ctx, action.Request{
		Row: row, PrimaryAccount: primary, Cache1H: cache1H, Home: runtime.Paths.Home, Config: runtime.Config,
	})
	return line, relocated, err
}
