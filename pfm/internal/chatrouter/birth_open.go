package chatrouter

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/heal"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// Opened is a chat put before a person, or left running where Seat says.
type Opened struct {
	Name    string
	Seat    chat.CallTarget
	Started bool // a stored chat was started; false is one that already ran
	// Attach is what the person's own terminal runs to see the chat, nil when the chat is already in front.
	Attach []string
	// Run is the chat itself for the pane of the caller, in Dir under Env, when it has no window of its own.
	Run      []string
	Dir      string
	Env      []string
	Warnings []string
	// Agent is a running Claude background agent: Claude's daemon runs it, in no terminal, and line opens it in the
	// person's own, "" for a door that shows a chat to nobody or keeps its terminal.
	Agent bool
	line  string
}

// DoorMCPOpen is Open's door for an agent, who starts a chat and shows it to nobody.
const DoorMCPOpen = "mcp.open"

// Open shows a chat, starting a stored one: a door of a person's own terminal ("picker") may get it in that
// very pane, any other door gets it in a window of its own.
func (verbs Verbs) Open(ctx context.Context, door, target string) (Opened, error) {
	return verbs.show(ctx, "open", door, target, Under{})
}

// Under is what a person chose for a stored chat about to start: zero is the primary account and its own cache.
type Under struct {
	Account int
	Cache1H *bool
	// Here is the caller's own pane, which the chat takes over though its terminal could give it a window.
	Here *spawn.BackendChoice
}

// OpenUnder is Open with that choice; a chat already running keeps what it runs under.
func (verbs Verbs) OpenUnder(ctx context.Context, door, target string, under Under) (Opened, error) {
	return verbs.show(ctx, "open", door, target, under)
}

// Switch is Open for a person already in a chat, which keeps running.
func (verbs Verbs) Switch(ctx context.Context, target string) (Opened, error) {
	return verbs.show(ctx, "switch", "cli.switch", target, Under{})
}

func (verbs Verbs) show(ctx context.Context, tool, door, target string, under Under) (Opened, error) {
	var opened Opened
	router, err := LocateCrosschat(verbs.Env, verbs.Runner)
	if err != nil {
		return opened, err
	}
	server, err := router.connect(ctx)
	if err != nil {
		return opened, lookupFailure(err)
	}
	defer server.close()
	row, engine, err := verbs.stored(ctx, server, target)
	if err != nil {
		return opened, lookupFailure(err)
	}
	opened.Name, opened.Started = cmp.Or(row.Name, row.Address), row.State == stateEnded
	refused := under.Here != nil && !opened.Started
	if row.KilledAt != 0 && !refused { // a refused open leaves the chat hidden
		if _, err := act(ctx, server, newRequest("unkill", nil, row.ChatID), target); err != nil {
			return opened, fmt.Errorf("unhide %s: %w", row.Address, err)
		}
		if _, err := verbs.LedgerUnkill(ctx, row.SessionID); err != nil {
			return opened, fmt.Errorf("unhide %s: %w", row.Address, err)
		}
	}
	flags := map[string]any{flagJSON: true}
	if door == DoorMCPOpen {
		flags["detached"] = true // no terminal of the person's moves to it
	} else { // a person is about to see the chat
		seen := &compose.Row{ID: row.SessionID}
		if seen.ID == "" || strings.HasPrefix(seen.ID, pendingID) {
			seen.ID = row.ChatID
		}
		if err := chat.ClearSchedulesSeen(ctx, verbs.Runtime.Paths, seen); err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm chat %s: %v\n", tool, err)
		}
	}
	// A restored pane takes over a chat whose engine is gone, never one running elsewhere.
	if refused {
		return opened, fmt.Errorf("chat %s already runs; open it with pfm chat open %s", opened.Name, row.Address)
	}
	if verbs.backgroundAgent(engine, row) {
		opened.Agent = true
		if tool == "open" && door != DoorMCPOpen {
			err = verbs.openAgent(ctx, &opened, row, under)
		}
		return opened, err
	}
	// A chat just killed may still be leaving: crosschat resumes it once it is gone, in the place named here.
	if opened.Started || row.KilledAt != 0 {
		var terminal Terminal
		if under.Here != nil {
			terminal = FreshTerminal(*under.Here, engine)
		} else if terminal, err = verbs.revivePlace(ctx, door, engine, row); err != nil {
			return opened, err
		}
		if under.Here != nil || terminal.Choice.InPlace {
			flags["here"] = true
		} else {
			flags["terminal"] = terminal.Choice.Backend
		}
		if opened.Started {
			launch, err := verbs.relaunch(ctx, server, terminal, engine, row, under)
			if err != nil {
				return opened, err
			}
			opened.Warnings = launch.Warnings
		}
		if router, err = verbs.routerAt(terminal); err != nil {
			return opened, err
		}
	}
	answer, err := verbs.display(ctx, router, newRequest(tool, flags, row.ChatID), target)
	if err != nil {
		return opened, err
	}
	shown, err := readLaunched(answer)
	opened.Seat, opened.Attach = verbs.seat(ctx, shown.Terminal), shown.Attach
	opened.Run, opened.Env = shown.Run, shown.Env
	if len(shown.Run) > 0 {
		var relocated string
		opened.Dir, relocated = launchnotice.Relocate(shown.Dir, verbs.Runtime.Paths.Home)
		if relocated != "" && !slices.Contains(opened.Warnings, relocated) {
			opened.Warnings = append(opened.Warnings, relocated)
		}
	}
	return opened, err
}

// display runs crosschat's open or switch, its command line's alone: its MCP server serves no verb that takes a
// terminal. A refusal is pfm's for target.
func (verbs Verbs) display(ctx context.Context, router Router, request Request, target string) (Answer, error) {
	answer, err := router.runAnswer(ctx, request, verbs.Warnings)
	if err == nil && answer.Exit != 0 {
		err = refuseChat(answer, target)
	}
	return answer, err
}

// revivePlace is where a stored chat opens again.
func (verbs Verbs) revivePlace(
	ctx context.Context, door string, engine pfmengine.ID, row storedChat,
) (Terminal, error) {
	recorded := ""
	if last := seatOf(row.Terminal); last.Backend == spawn.BackendHerdr {
		recorded = last.SocketPath
	}
	choice, err := chat.RevivePlace(ctx, door, recorded, verbs.Runtime)
	if err != nil {
		return Terminal{}, err
	}
	if choice.InPlace && choice.Backend == spawn.BackendHerdr {
		if choice.InPlace, err = verbs.OpensInPlace(ctx, choice, row.Directory, row.SessionID); err != nil {
			return Terminal{}, fmt.Errorf("place the open of chat %s: %w", row.Address, err)
		}
	}
	return FreshTerminal(choice, engine), nil
}

// relaunch gives a stored chat today's launch line for terminal, on the account chosen for it, else the
// primary one of its engine; the chat stays stored. A Codex thread whose history is wedged is repaired first,
// while nothing runs it.
func (verbs Verbs) relaunch(
	ctx context.Context, server *conn, terminal Terminal, engine pfmengine.ID, row storedChat, under Under,
) (Launch, error) {
	runtime := verbs.Runtime
	account := under.Account
	if account == 0 {
		primary, err := fleet.PrimaryAccount(runtime.Paths, runtime.Config)
		if err != nil {
			return Launch{}, err
		}
		account = runtime.Config.PrimaryAccountFor(engine, primary)
	}
	if engine == pfmengine.Codex {
		if home, found := runtime.Config.CodexAccountByID(account); found {
			if message := heal.Thread(ctx, home.Home, row.SessionID); message != "" {
				fmt.Fprintln(verbs.Warnings, message)
			}
		}
	}
	title := row.Name
	if row.Unnamed {
		title = ""
	}
	launch, err := verbs.ResumedLaunch(engine, account, under.Cache1H, row.Directory, title, terminal.Choice.Backend)
	if err != nil {
		return Launch{}, err
	}
	flags := launch.reloadFlags()
	flags[keyChat] = row.ChatID
	_, err = act(ctx, server, launchRequest("reload", flags, nil, launch.Args), row.Address)
	return launch, err
}

// ResumedLaunch is today's launch line for a conversation started again on account: opening a stored chat and
// reloading one onto another account render it here. A directory that is gone gives way to the one Relocate names.
func (verbs Verbs) ResumedLaunch(
	engine pfmengine.ID, account int, cache1H *bool, directory, name, terminal string,
) (Launch, error) {
	directory, relocated := launchnotice.Relocate(directory, verbs.Runtime.Paths.Home)
	launch, err := verbs.launch(LaunchInput{
		Engine: engine, Account: account, Cache1H: cache1H, Directory: directory,
		Name: name, Resumed: true, Terminal: terminal,
	})
	if err != nil {
		return Launch{}, err
	}
	if relocated != "" {
		launch.Moved = true
		launch.Warnings = append(launch.Warnings, relocated)
	}
	return launch, nil
}
