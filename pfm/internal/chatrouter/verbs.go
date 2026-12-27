package chatrouter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/herdr/paint"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// Verbs is the chat verb layer both doors call, `pfm chat` and the chat MCP server. The verbs declared
// here run on crosschat, whatever it answers; the embedded ones are pfm's own until they move.
type Verbs struct {
	chat.Verbs
	Env    paths.Env
	Runner deps.Runner
	// Session is the address pfm itself finds for a name crosschat does not know (a chat closed before
	// crosschat, a tmux session name, a raw pane): its session id, else its terminal. "" is none.
	Session func(ctx context.Context, name string) (string, error)
	// Panes is the session name and pid of every pane of the tmux server at socket, by pane id.
	Panes func(ctx context.Context, socket string) (map[string]PaneFacts, error)
	// HerdrPanes is the pane showing each terminal of the Herdr server at socket: crosschat names a chat by its
	// terminal, a person by its pane.
	HerdrPanes func(ctx context.Context, socket string) (map[string]HerdrPane, error)
	// Seats is every seat pfm holds: a chat that ended while its Herdr seat stands was lost with its pane.
	Seats func(ctx context.Context) ([]fleetdb.Seat, error)
	// Presence is each seat's Herdr presence.
	Presence func(ctx context.Context, seats []herdr.Seat) []string
	// Record keeps a call that went through in pfm's comms ledger.
	Record func(ctx context.Context, event fleetdb.CommsEvent) error
	// Places is the fleet's places, and Focused whether Herdr shows a terminal: what Space files a chat by.
	Places  func(ctx context.Context, runtime *pfmconfig.Runtime) (*place.Fleet, error)
	Focused func(ctx context.Context, socket, terminal string) (bool, error)
	// OpensInPlace is whether chat id of directory opens in the caller's own Herdr pane choice names, or in a tab
	// of its own place's workspace.
	OpensInPlace func(ctx context.Context, choice spawn.BackendChoice, directory, id string) (bool, error)
	// OpenAgent is the shell line that opens a Claude background agent's row (chat.RowLine).
	OpenAgent func(
		ctx context.Context, row compose.Row, account int, cache1H bool, warnings io.Writer,
	) (line, relocated string, err error)
}

// NewVerbs is the verb layer over runtime.
func NewVerbs(runtime *pfmconfig.Runtime, runner deps.Runner, env paths.Env, warnings io.Writer) Verbs {
	return Verbs{
		Verbs: chat.Verbs{Runtime: runtime, Warnings: warnings}, Env: env, Runner: runner,
		Record: chat.CommsRecorder(runtime.Paths),
		Places: paint.Places, Focused: spawn.HerdrTerminalFocused,
		Panes: tmuxPanes, HerdrPanes: herdrPanes,
		OpensInPlace: func(ctx context.Context, choice spawn.BackendChoice, directory, id string) (bool, error) {
			return spawn.HerdrOpensInPlace(ctx, runtime.Paths, choice, directory, id)
		},
		OpenAgent: func(
			ctx context.Context, row compose.Row, account int, cache1H bool, warnings io.Writer,
		) (line, relocated string, err error) {
			return chat.RowLine(ctx, row, account, cache1H, warnings, *runtime)
		},
		Seats: func(ctx context.Context) ([]fleetdb.Seat, error) { return fleetdb.ReadSeats(ctx, runtime.Paths) },
		Presence: func(ctx context.Context, seats []herdr.Seat) []string {
			return chat.HerdrPresence(ctx, warnings, runtime.Paths, runtime.Config.Claude.Binary, seats)
		},
		Session: func(ctx context.Context, name string) (string, error) {
			target, err := chat.Target(ctx, name, runtime)
			if errors.Is(err, chat.ErrUnknownChat) {
				return "", nil
			}
			if err != nil {
				return "", chat.TargetRefusal(err, name)
			}
			return FoundAddress(target, runtime.Paths)
		},
	}
}

// FoundAddress is a chat pfm found as crosschat addresses it: by session id, or by tmux pane while pfm knows
// no session there.
func FoundAddress(found headless.Chat, values paths.Values) (string, error) {
	if found.ID != "" || found.Pane == "" || found.Backend == spawn.BackendHerdr {
		return found.ID, nil
	}
	socket, err := values.SocketUnder(found.Socket)
	if err != nil {
		return "", fmt.Errorf("address pane %s: %w", found.Pane, err)
	}
	return TmuxTerminal(socket, found.Pane), nil
}

func (verbs Verbs) connect(ctx context.Context) (*conn, error) {
	router, err := LocateCrosschat(verbs.Env, verbs.Runner)
	if err != nil {
		return nil, err
	}
	return router.connect(ctx)
}

// ask calls tool on the chat target names, its positional words after the target's. A name crosschat
// does not know is asked once more by the session id pfm's index holds for it. An exit outside ok is a
// refusal (chat.Refusal) or an error.
func (verbs Verbs) request(
	ctx context.Context, server *conn, tool, target string, words []string, flags map[string]any, ok ...int,
) (Answer, error) {
	address := target
	if self, scoped := chat.ScopedSelf(ctx); scoped && self.ID != "" && isSelf(target) {
		address = self.ID
	}
	send := func(address string) (Answer, error) {
		return server.ask(ctx, newRequest(tool, flags, append([]string{address}, words...)...))
	}
	answer, err := send(address)
	if err != nil {
		return Answer{}, err
	}
	if answer.Exit == codeNoSuchChat {
		session, err := verbs.Session(ctx, target)
		if err != nil {
			return Answer{}, err
		}
		if session != "" && session != address {
			if answer, err = send(session); err != nil {
				return Answer{}, err
			}
		}
	}
	if answer.Exit != 0 && !slices.Contains(ok, answer.Exit) {
		return Answer{}, refuseChat(answer, target)
	}
	return answer, nil
}

// ambiguousMessage is crosschat's word for a name several chats answer to.
var ambiguousMessage = regexp.MustCompile(`matches \d+ chats`)

// refuseChat is crosschat's failing exit as pfm refuses target: its code, and pfm's words where pfm has them.
func refuseChat(answer Answer, target string) error {
	switch message := failureLine(answer.Text); answer.Exit {
	case codeNoSuchChat:
		return pfmcall.UnknownChat(target)
	case codeNotRunning:
		return pfmcall.NotRunning(target)
	case codeNoTerminal:
		return pfmcall.Refusal{Status: pfmcall.StatusDead, Code: pfmcall.CodeDead, Message: message}
	case codeUsage: // crosschat's one exit for both a name several chats answer to and a bad request
		if ambiguousMessage.MatchString(message) {
			return pfmcall.AmbiguousChat(message)
		}
		usage := strings.TrimPrefix(strings.TrimSpace(answer.Text), "crosschat: ")
		return errors.New(strings.TrimPrefix(usage, "crosschat "))
	default:
		return errors.New(message)
	}
}

// failureLine is the line a failed verb ends on, without crosschat's own prefix.
func failureLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimPrefix(lines[len(lines)-1], "crosschat: ")
}

// Last is the chat's last answer; a chat without one, or a Codex chat in the middle of a turn, is refused.
func (verbs Verbs) Last(ctx context.Context, request chat.LastRequest) (chat.LastResult, error) {
	result := chat.LastResult{Chat: headless.Chat{Name: request.Target}}
	server, err := verbs.connect(ctx)
	if err != nil {
		return result, err
	}
	defer server.close()
	answer, err := verbs.request(ctx, server, "last", request.Target, nil, map[string]any{flagJSON: true})
	if err != nil {
		return result, err
	}
	return readLast(answer.JSON, request.Target)
}

// Capture is the chat's scrollback, its last tail rows (0 every row).
func (verbs Verbs) Capture(ctx context.Context, target string, tail int) (chat.Captured, error) {
	captured := chat.Captured{Chat: headless.Chat{Name: target}}
	server, err := verbs.connect(ctx)
	if err != nil {
		return captured, err
	}
	defer server.close()
	answer, err := verbs.request(ctx, server, "capture", target, nil, nil)
	if err != nil {
		return captured, err
	}
	screen, err := readScreen(answer.JSON)
	captured.Seat = verbs.seat(ctx, screen.Terminal)
	captured.Text, captured.Truncated = chat.TailRows(screen.Screen, tail)
	return captured, err
}

// Keys presses keys in the chat; with Capture the screen after them.
func (verbs Verbs) Keys(ctx context.Context, target string, request chat.KeysRequest) (chat.Keyed, error) {
	keyed := chat.Keyed{Chat: headless.Chat{Name: target}}
	server, err := verbs.connect(ctx)
	if err != nil {
		return keyed, err
	}
	defer server.close()
	flags := map[string]any{"delay": strconv.FormatInt(request.Delay.Milliseconds(), 10)}
	if request.Literal {
		flags["literal"] = true
	}
	if request.Capture {
		flags["capture"] = true
	}
	answer, err := verbs.request(ctx, server, "keys", target, request.Keys, flags)
	if err != nil {
		return keyed, err
	}
	screen, err := readScreen(answer.JSON)
	if screen.Address != "" {
		keyed.Chat.Name = screen.Address
	}
	keyed.Seat = verbs.seat(ctx, screen.Terminal)
	keyed.Sent, keyed.Landed = chat.KeysSent{Count: len(request.Keys)}, true
	if request.Capture {
		keyed.Sent.Screen, _ = chat.TailRows(screen.Screen, 0)
	}
	return keyed, err
}

// TmuxTerminal is a tmux pane as crosschat names a chat's terminal.
func TmuxTerminal(socket, pane string) string { return "tmux:" + socket + ":" + pane }
