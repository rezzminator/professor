// open.go: what a picked row does, asked of crosschat through chatrouter.Verbs.

package picker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

// pickerDoor is the person's own terminal, which may get a chat in that very pane.
const pickerDoor = "picker"

// children starts what the picker's verbs run: the caller's runner, handed to Run.
var children deps.Runner

// newVerbs is the verb layer the picker acts through; a test hands in a fake crosschat.
var newVerbs = func(runtime *pfmconfig.Runtime, warnings io.Writer) chatrouter.Verbs {
	return chatrouter.NewVerbs(runtime, children, paths.OSEnv{}, warnings)
}

// openGate asks whether a live chat born under another account or cache reboots before it is attached.
var openGate action.Gate = action.DeviceGate{}

// openPickedRow opens one composed row. primary is the account a new chat starts on and a live one is held to;
// for a stored chat it is the resume walk's choice, 0 for the primary account of its engine. prompt opens a new chat.
func openPickedRow(
	ctx context.Context,
	row compose.Row,
	primary int,
	cache1H bool,
	prompt string,
	stdout, stderr io.Writer,
	runtime *pfmconfig.Runtime,
) int {
	// crosschat has no terminal to show for a Claude daemon agent or a booting process.
	if row.Kind == compose.Agent || row.Kind == compose.Booting {
		return pfmchat.OpenRow(ctx, row, primary, cache1H, stdout, stderr, runtime)
	}
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return reportOpen(stderr, err)
	}
	verbs := newVerbs(&effective, stderr)
	switch {
	case compose.IsNewChatKind(row.Kind):
		return startPickedChat(ctx, verbs, row, primary, cache1H, prompt, stdout, stderr)
	case row.Kind.IsLiveSeat():
		target, err := crosschatAddress(row, effective.Paths)
		if err == nil {
			err = rebootToMatch(ctx, verbs, row, primary, cache1H, stderr)
		}
		if err != nil {
			return reportOpen(stderr, err)
		}
		opened, err := verbs.Open(ctx, pickerDoor, target)
		return showPicked(ctx, opened, err, effective.Paths, stdout, stderr)
	case row.Kind.IsResumable():
		if row.Workbench != "" {
			if info, err := os.Stat(row.CWD); err != nil || !info.IsDir() {
				fmt.Fprintf(stderr, "open: workbench directory %s is missing\n", row.CWD)
				return 1
			}
		}
		under := chatrouter.Under{Account: primary, Cache1H: &cache1H}
		opened, err := verbs.OpenUnder(ctx, pickerDoor, row.ID, under)
		return showPicked(ctx, opened, err, effective.Paths, stdout, stderr)
	}
	return reportOpen(stderr, fmt.Errorf("row %s of kind %s cannot be opened", row.ShownName(), row.Kind))
}

// crosschatAddress is a row as crosschat addresses it: its session id, else its tmux pane.
func crosschatAddress(row compose.Row, values paths.Values) (string, error) {
	return chatrouter.FoundAddress(headless.Chat{
		ID: row.ID, Socket: row.Socket, Pane: row.PaneID, Backend: row.Backend,
	}, values)
}

// startPickedChat starts a new chat in front of the person. A workbench's new Claude chat takes its name first.
func startPickedChat(
	ctx context.Context,
	verbs chatrouter.Verbs,
	row compose.Row,
	account int,
	cache1H bool,
	prompt string,
	stdout, stderr io.Writer,
) int {
	runtime := verbs.Runtime
	if row.Workbench != "" {
		if info, err := os.Stat(row.CWD); err != nil || !info.IsDir() {
			fmt.Fprintf(stderr, "open: workbench directory %s is missing\n", row.CWD)
			return 1
		}
	}
	engine, err := compose.EngineForKindChecked(row.Kind)
	if err != nil {
		return reportOpen(stderr, err)
	}
	var claim pfmchat.NameReservation
	if row.Kind == compose.NewClaude && row.Workbench != "" {
		if claim, _, err = pfmchat.ReserveWorkbenchName(ctx, row.CWD, stderr, runtime); err != nil {
			return reportOpen(stderr, err)
		}
		ctx = pfmchat.WithWorkbenchNameReservation(ctx, claim)
	}
	directory, relocated := launchnotice.Relocate(row.CWD, runtime.Paths.Home)
	choice, err := pfmchat.BirthBackend(ctx, pickerDoor, runtime.Config.Chat.Backend)
	if err != nil {
		return reportOpen(stderr, errors.Join(err, claim.Release()))
	}
	input := chatrouter.LaunchInput{
		Engine: engine, Account: account, Directory: directory,
		Name: claim.Name, Automatic: claim.Name != "", Space: row.Space,
	}
	if pfmengine.OffersCache(engine) {
		input.Cache1H = &cache1H
	}
	born, err := verbs.New(ctx, chatrouter.NewRequest{
		LaunchInput: input, Terminal: chatrouter.FreshTerminal(choice, engine),
		Prompt: prompt, Attended: true, Attach: true,
	})
	if claim.Name != "" {
		err = pfmchat.CommitWorkbenchLaunch(ctx, err == nil, claim.Name, err)
	}
	if err != nil {
		return reportOpen(stderr, err)
	}
	warnings := born.Launch.Warnings
	if relocated != "" {
		warnings = append(warnings, relocated)
	}
	return dispatchOpened(ctx, born.Line(runtime.Paths), warnings, stdout, stderr)
}

func showPicked(
	ctx context.Context,
	opened chatrouter.Opened,
	err error,
	values paths.Values,
	stdout, stderr io.Writer,
) int {
	if err != nil {
		return reportOpen(stderr, err)
	}
	return dispatchOpened(ctx, opened.Line(values), opened.Warnings, stdout, stderr)
}

// dispatchOpened hands the terminal to the chat. Warnings are held for Enter first: the attach covers them.
func dispatchOpened(ctx context.Context, line string, warnings []string, stdout, stderr io.Writer) int {
	launchnotice.Hold(stderr, "pfm chat open", warnings)
	if line == "" {
		return 0
	}
	pfmchat.FinishBeforeDispatch(ctx)
	if err := action.Dispatch(stdout, line); err != nil {
		fmt.Fprintf(stderr, "pfm chat open: execute action: %v\n", err)
		return spawn.FailureCode(err)
	}
	return 0
}

// reportOpen prints an open that failed and returns its exit code.
func reportOpen(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
	var refusal pfmcall.Refusal
	if errors.As(err, &refusal) && refusal.Code != 0 {
		return refusal.Code
	}
	return spawn.FailureCode(err)
}

// readCrosschat is a refresh pass's look at crosschat: kills made straight there into pfm's ledger, then the
// live states and fired schedules.
func readCrosschat(
	runtime *pfmconfig.Runtime, warnings io.Writer,
) func(context.Context, *store.Store) (chatrouter.LiveReading, error) {
	verbs := newVerbs(runtime, warnings)
	return func(ctx context.Context, database *store.Store) (chatrouter.LiveReading, error) {
		imported := verbs.ImportKills(ctx, database)
		reading, err := verbs.Live(ctx)
		return reading, errors.Join(imported, err)
	}
}

// openRebooted opens the row a reboot was asked for, under the account the person picked.
func openRebooted(
	ctx context.Context,
	outcome ui.Outcome,
	cache1H bool,
	resolved paths.Values,
	stdout, stderr io.Writer,
	runtime *pfmconfig.Runtime,
) int {
	if outcome.Row.Kind.IsLiveSeat() {
		// The reboot just put the chat under this account: the open asks nothing.
		target, err := crosschatAddress(outcome.Row, resolved)
		if err != nil {
			return reportOpen(stderr, err)
		}
		opened, err := newVerbs(runtime, stderr).Open(ctx, pickerDoor, target)
		return showPicked(ctx, opened, err, resolved, stdout, stderr)
	}
	return openRow(ctx, outcome.Row, outcome.PrimaryAccount, cache1H, "", stdout, stderr, runtime)
}
