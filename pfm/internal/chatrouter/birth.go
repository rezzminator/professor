package chatrouter

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// The verbs that start a chat or put one before a person: New, Branch, Open, Switch and Space. pfm chooses
// the terminal (spawn.Place) and the launch line (launch.go), crosschat starts the chat in it, and pfm's
// launcher keeps the records of the start (hookentry.SeatEngine).

const (
	// envTmuxServer names the tmux server crosschat starts a chat in. pfm gives every chat its own.
	envTmuxServer = "CROSSCHAT_TMUX_SOCKET"
	stateEnded    = "ended"
	pendingID     = "pending:" // opens the session id of a chat whose engine has begun none

	codeTurnFailed = 8 // the model server refused the turn
	// launchReplySeconds is how long a launch with a prompt watches the first turn: long enough for a model
	// server that refuses the request outright, short enough that a chat at work costs a script seconds.
	launchReplySeconds = 10
	// launchBeginLimit is how long a slow engine gets to begin its session after that.
	launchBeginLimit = 90 * time.Second
)

// Terminal is where a chat is started: the placement pfm chose, and in tmux the server of its own.
type Terminal struct {
	Choice spawn.BackendChoice
	Socket string
}

// FreshTerminal is choice with a tmux server name of the chat's own.
func FreshTerminal(choice spawn.BackendChoice, engine pfmengine.ID) Terminal {
	return Terminal{Choice: choice, Socket: spawn.FreshSocket(engine)}
}

// connectAt is connect to a crosschat that starts chats in terminal.
func (verbs Verbs) connectAt(ctx context.Context, terminal Terminal) (*conn, error) {
	router, err := verbs.routerAt(terminal)
	if err != nil {
		return nil, err
	}
	return router.connect(ctx)
}

func (verbs Verbs) routerAt(terminal Terminal) (Router, error) {
	router, err := LocateCrosschat(verbs.Env, verbs.Runner)
	if err != nil {
		return router, err
	}
	if terminal.Choice.Backend == spawn.BackendHerdr {
		router.Env = []string{herdr.EnvSocket + "=" + terminal.Choice.HerdrSocket}
		return router, nil
	}
	if err := paths.EnsureTmuxDir(verbs.Runtime.Paths.TmuxDir); err != nil {
		return router, err
	}
	router.Env = []string{envTmuxServer + "=" + filepath.Join(verbs.Runtime.Paths.TmuxDir, terminal.Socket)}
	router.Outlives = true
	return router, nil
}

// launched is the result of crosschat's new, branch, open and switch; new with a wait also carries a turn.
type launched struct {
	Address  string   `json:"address"`
	ChatID   string   `json:"chat_id"`
	Terminal string   `json:"terminal"`
	Attach   []string `json:"attach"`
	Run      []string `json:"run"`
	Dir      string   `json:"dir"`
	Env      []string `json:"env"`
	Outcome  string   `json:"outcome"`
	Error    string   `json:"error"`
}

func readLaunched(answer Answer) (launched, error) {
	var row launched
	if len(answer.JSON) == 0 {
		return row, nil
	}
	if err := json.Unmarshal(answer.JSON, &row); err != nil {
		return row, fmt.Errorf("read crosschat's started chat: %w", err)
	}
	return row, nil
}

// NewRequest is one chat to start. Terminal is chosen by the caller, who may have written the chat's prompt
// state under its server's name.
type NewRequest struct {
	LaunchInput
	Terminal Terminal
	Prompt   string
	// Await waits for the first answer, Timeout seconds (0 for no limit), until Settle seconds of quiet.
	Await           bool
	Timeout, Settle int
	Progress        io.Writer // with Await, unless nil, gets the chat's turns as they happen
	Attach          bool
	// Attended is a chat a person starts in front of them, who answers Codex's folder question himself.
	Attended bool
	Clock    clock.Clock // nil is the real one
}

// Born is a chat crosschat started.
type Born struct {
	Address, ChatID string
	Seat            chat.CallTarget
	Attach          []string
	// Run in Dir with Env becomes the chat in the caller's own pane (NewRequest.Attach in place): nothing is started
	// before it runs, so such a chat has no ChatID, Address or Turn yet.
	Run, Env []string
	Dir      string
	Launch   Launch
	// Turn is the first turn of an awaited chat, and TurnErr what ended the wait, as Ask gives them. Without
	// Await TurnErr is a prompt the model never took or refused, nil while the chat is at work.
	Turn    headless.Turn
	TurnErr error
}

// New starts a chat. An error is a chat that was not started; what its first turn came to is in Born.
func (verbs Verbs) New(ctx context.Context, request NewRequest) (Born, error) {
	var born Born
	request.LaunchInput.Terminal = request.Terminal.Choice.Backend
	space, label, err := verbs.birthSpace(ctx, &request.Terminal.Choice, request.Directory, request.Space)
	if err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm chat new: %v\n", err)
	}
	request.Space = space
	if born.Launch, err = verbs.launch(request.LaunchInput); err != nil {
		return born, err
	}
	if request.Engine == pfmengine.Codex && !request.Attended {
		trust, err := codexFolderTrust(born.Launch.Home, request.Directory)
		if err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm chat new: %v\n", err)
		}
		born.Launch.Args = append(born.Launch.Args, trust...)
	}
	flags := born.Launch.flags()
	flags["engine"] = engineName(request.Engine)
	flags["directory"] = request.Directory
	here := request.Attach && request.Terminal.Choice.InPlace && request.Terminal.Choice.Backend == spawn.BackendHerdr
	if request.Name != "" {
		flags["name"] = request.Name
	}
	if label != "" {
		flags["space"] = label
	}
	if here {
		return verbs.newInPlace(ctx, request, born, flags)
	}
	flags[flagJSON], flags["terminal"] = true, request.Terminal.Choice.Backend
	if request.Attach {
		flags["attach"] = true
	}
	if request.Prompt != "" && !request.Attended { // a person at the chat reads its first turn himself
		flags["wait"], flags["settle"] = strconv.Itoa(launchReplySeconds), "1"
		if request.Await {
			flags["wait"], flags["settle"] = strconv.Itoa(request.Timeout), strconv.Itoa(request.Settle)
		}
	}
	var words []string
	switch {
	case strings.HasPrefix(request.Prompt, "-"): // crosschat would read it as a flag
		path, remove, err := atomicfile.WriteScratch(verbs.Runtime.Paths.SIDDir, "prompt-*", []byte(request.Prompt))
		if err != nil {
			return born, fmt.Errorf("hand the prompt over: %w", err)
		}
		defer remove()
		flags["prompt-file"] = path
	case request.Prompt != "":
		words = []string{request.Prompt}
	}
	started := cmp.Or(request.Clock, clock.Real).Now()
	answer, err := verbs.start(ctx, request, launchRequest(flagNew, flags, words, born.Launch.Args))
	if err != nil {
		return born, err
	}
	row, err := readLaunched(answer)
	if err != nil {
		return born, err
	}
	if row.ChatID == "" {
		return born, errors.New(cmp.Or(failureLine(answer.Text), "crosschat started no chat"))
	}
	seat := verbs.seat(ctx, row.Terminal)
	born.Address, born.ChatID, born.Attach, born.Seat = row.Address, row.ChatID, row.Attach, seat
	verbs.recordSpawn(ctx, request, born, started)
	switch {
	case request.Prompt == "" || request.Attended:
	case request.Await:
		born.Turn, born.TurnErr = readTurn(answer.JSON)
	default:
		born.TurnErr = verbs.promptTaken(ctx, request, row)
	}
	return born, nil
}

// launchRequest is a verb whose engine arguments follow "--", after its own words.
func launchRequest(tool string, flags map[string]any, words, engineArgs []string) Request {
	request := newRequest(tool, flags)
	request.Args[keyArgs] = slices.Concat(words, []string{"--"}, engineArgs)
	return request
}

// recordSpawn keeps the birth in pfm's comms ledger; a ledger that fails costs a warning, never the chat.
func (verbs Verbs) recordSpawn(ctx context.Context, request NewRequest, born Born, at time.Time) {
	target := cmp.Or(request.Name, born.Address, born.Seat.Pane)
	if err := verbs.Record(ctx, fleetdb.CommsEvent{
		AtNS:           at.UnixNano(),
		Kind:           fleetdb.KindSpawn,
		SenderSession:  request.Parent,
		Target:         target,
		ReceiverSocket: born.Seat.SocketPath,
		ReceiverPane:   born.Seat.Pane,
		Message:        request.Prompt,
	}); err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm: comms ledger: %v\n", err)
	}
}
