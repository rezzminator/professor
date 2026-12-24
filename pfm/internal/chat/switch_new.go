package chat

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// NewSwitch carries `pfm chat new --switch` from its launch to its switch:
// the launch prints nothing of its own, its stderr is held, and Finish
// switches to the chat it started as `pfm chat switch` does.
type NewSwitch struct {
	// Seat is the native seat a Herdr launch started; Socket the tmux server
	// a tmux launch started.
	Seat   fleetdb.Seat
	Socket string
	// unnamed is the new-chat row an unnamed launch hands Finish (Unnamed),
	// opened detached where the launch was placed (placement).
	unnamed        *compose.Row
	placement      spawn.BackendChoice
	on             bool
	held           bytes.Buffer
	stdout, stderr io.Writer
}

// HoldForSwitch returns a launch's NewSwitch and the writers the launch prints
// to: with on, nothing on stdout and stderr held; without it, the writers as
// they are and a NewSwitch whose Finish changes nothing.
func HoldForSwitch(on bool, stdout, stderr io.Writer) (*NewSwitch, io.Writer, io.Writer) {
	launch := &NewSwitch{on: on, stdout: stdout, stderr: stderr}
	if !on {
		return launch, stdout, stderr
	}
	return launch, io.Discard, &launch.held
}

// Finish ends a launch with its switch and returns the exit code: a launch
// that failed is one stderr line naming its cause and keeps its code; the chat
// a launch started is switched to.
func (launch *NewSwitch) Finish(ctx context.Context, code int, runtime *pfmconfig.Runtime) int {
	if !launch.on {
		return code
	}
	if code != 0 {
		message := ""
		if launch.held.Len() == 0 {
			message = fmt.Sprintf("pfm chat new exited %d", code)
		}
		failure := Refusal{Status: pfmcall.StatusError, Code: code, Message: message}
		return switchAnswer("", failure, &launch.held, launch.stdout, launch.stderr)
	}
	var line string
	var err error
	switch seat := launch.Seat; {
	case launch.unnamed != nil:
		line, err = launch.openUnnamed(ctx, runtime)
	case seat.SeatID != "":
		name := cmp.Or(seat.Name, seat.SessionID)
		line, err = showOpened(ctx, name, action.OpenResult{
			Name: name, Socket: seat.HerdrSocket, Pane: seat.HerdrPane, Detail: spawn.HerdrLocation(seat),
		}, "", &launch.held)
	case launch.Socket != "":
		line, err = switchTarget(ctx, launch.Socket, &launch.held, runtime)
	default:
		err = errors.New("the launch started no chat to switch to")
	}
	return switchAnswer(line, err, &launch.held, launch.stdout, launch.stderr)
}

// unnamedSwitchFlags are the flags of `pfm chat new` the picker's new-chat row
// carries: an unnamed launch with --switch refuses every other.
const unnamedSwitchFlags = "name engine cwd backend account switch"

// Unnamed hands Finish an unnamed `pfm chat new --switch`: the picker's
// new-chat row of engine in dir, opened detached under account where the
// launch was placed (placement), so the headless launch and its naming law
// never run. A flag or prompt that row cannot carry is refused: one line on
// the held stderr and code 2.
func (launch *NewSwitch) Unnamed(
	flags *flag.FlagSet,
	prompt []string,
	engine pfmengine.ID,
	dir string,
	account int,
	placement spawn.BackendChoice,
) int {
	refused := ""
	flags.Visit(func(set *flag.Flag) {
		if refused == "" && !slices.Contains(strings.Fields(unnamedSwitchFlags), set.Name) {
			refused = "--" + set.Name
		}
	})
	if refused == "" && len(prompt) > 0 {
		refused = "prompt"
	}
	if refused != "" {
		fmt.Fprintf(&launch.held, "pfm chat new: --switch without --name takes no %s\n", refused)
		return 2
	}
	kind, known := compose.NewKindFor(engine)
	if !known {
		fmt.Fprintf(&launch.held, "pfm chat new: engine %q has no new-chat row\n", engine)
		return 2
	}
	row := compose.Row{Kind: kind, Name: naming.Unnamed, CWD: dir, Account: account}
	// A lookup that failed is reported by the open's workbench persona (action.applyWorkbench).
	if bench, found, err := workbench.Nearest(dir); err == nil && found && bench.Err == nil {
		row.Workbench = bench.Dir
	}
	launch.unnamed, launch.placement = &row, placement
	return 0
}

// openUnnamed opens an unnamed launch's new-chat row through the picker's
// detached door (openDetachedRow) where the launch was placed and shows it,
// named as pfm ls names it: by the name its workbench gave it, else unnamed.
func (launch *NewSwitch) openUnnamed(ctx context.Context, runtime *pfmconfig.Runtime) (string, error) {
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return "", err
	}
	row := *launch.unnamed
	result, err := openDetachedRow(WithPlacement(ctx, launch.placement), row, row.Account, &launch.held, effective)
	if err != nil {
		return "", err
	}
	reach := "reach it with pfm chat open " + result.Socket
	return showOpened(ctx, cmp.Or(result.Name, row.ShownName()), result, reach, &launch.held)
}
