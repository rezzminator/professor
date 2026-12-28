package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	sendBound     = 30 * time.Second
	commandLength = 200
	namedAtMost   = 5
)

// killNotice tells a chat what the kernel killed.
func killNotice(dead losses, limit uint64, configPath string) string {
	var stopped []string
	for _, one := range dead.named[:min(len(dead.named), namedAtMost)] {
		command := []rune(strings.Join(strings.Fields(strings.Join(one.argv, " ")), " "))
		stopped = append(stopped, fmt.Sprintf("%#q (pid %d, holding %.1f GB)",
			string(command[:min(len(command), commandLength)]), one.pid, float64(one.bytes)/(1<<30)))
	}
	if more := len(dead.named) - len(stopped); more > 0 {
		stopped = append(stopped, fmt.Sprintf("%d more", more))
	}
	largest, again, them := "the largest was stopped: ", "It", "it"
	if uint64(len(dead.named))+dead.unnamed > 1 {
		largest, again, them = "the largest were stopped: ", "They", "them"
	}
	if dead.unnamed > 0 {
		count := "one"
		if dead.unnamed > 1 {
			count = fmt.Sprint(dead.unnamed)
		}
		stopped = append(stopped, count+" that pfm could not name, gone before it was seen")
	}
	return fmt.Sprintf("pfm: this chat's programs together went past the %d GB memory limit, so %s%s. "+
		"The chat and its other programs go on. %s will be stopped again if rerun unchanged: run %s with less memory, "+
		"or in smaller parts. The limit is %s in %s.",
		limit>>30, largest, strings.Join(stopped, ", "), again, them, config.KeyChatMemoryLimitGB, configPath)
}

// errWaits marks a message that crosschat keeps but the chat has not taken yet: told in the log, never sent again.
var errWaits = errors.New("the message waits in crosschat")

// delivery is how one message to a chat ended.
type delivery struct {
	scope string
	dead  losses
	err   error
}

// tell sends chat its losses, at most once a minute; the pass goes on meanwhile.
func (keeper *Keeper) tell(ctx context.Context, name string, chat *chat) {
	state := keeper.scopes[name]
	now := keeper.Clock.Now()
	if state.dead.none() || state.busy || !state.last.IsZero() && now.Sub(state.last) < tellInterval {
		return
	}
	target := addressOf(chat)
	if target == "" {
		keeper.fault(fmt.Errorf("chat %s is not told what was stopped: nothing names it", chat.label()))
		state.dead = losses{}
		return
	}
	dead, text, label := state.dead, killNotice(state.dead, state.limit, keeper.Runtime.Config.Path), chat.label()
	state.dead, state.last, state.busy = losses{}, now, true
	state.sending = dead
	keeper.inFlight++
	// A stop must not cut a delivery halfway: it is waited for, within its own bound.
	send, cancel := clock.WithTimeout(context.WithoutCancel(ctx), keeper.Clock, clock.Bound(sendBound))
	go func() {
		defer cancel()
		err := keeper.Send(send, target, text)
		if err != nil {
			err = fmt.Errorf("tell chat %s what was stopped: %w", label, err)
		}
		keeper.sent <- delivery{name, dead, err}
	}()
}

// collect takes in the messages that have ended; what did not arrive waits for the next one.
func (keeper *Keeper) collect() {
	for {
		select {
		case ended := <-keeper.sent:
			keeper.arrived(ended)
		default:
			return
		}
	}
}

func (keeper *Keeper) arrived(ended delivery) {
	keeper.inFlight--
	keeper.fault(ended.err)
	if state := keeper.scopes[ended.scope]; state != nil {
		state.busy, state.sending = false, losses{}
		if ended.err != nil && !errors.Is(ended.err, errWaits) {
			state.dead = ended.dead.with(state.dead)
		}
	}
}

// settle waits for the messages still on their way.
func (keeper *Keeper) settle(ctx context.Context) {
	for keeper.inFlight > 0 {
		select {
		case ended := <-keeper.sent:
			keeper.arrived(ended)
		case <-ctx.Done():
			return
		}
	}
	_ = keeper.settled()
}

// addressOf names chat to the message door: a Herdr seat by itself, a tmux chat by its terminal, a turn without
// one by crosschat's own name: the terminal such a turn inherits is another chat's.
func addressOf(chat *chat) string {
	if chat.seat != "" {
		return seatTarget + chat.seat
	}
	if pane := terminalOf(chat.environ); chat.tmux && pane.TMUX != "" {
		return chatrouter.TmuxTerminal(pane.TMUX, pane.TMUXPane)
	}
	return chat.id()
}

const seatTarget = "seat:"

// sender sends through the door every message to a chat takes. A Herdr seat is asked for its present
// session at that moment: a chat changes session, never seat.
func (keeper *Keeper) sender(
	runner deps.Runner, env paths.Env, warnings io.Writer,
) func(ctx context.Context, target, message string) error {
	runtime := keeper.Runtime
	return func(ctx context.Context, target, message string) error {
		if seat, isSeat := strings.CutPrefix(target, seatTarget); isSeat {
			seats, err := fleetdb.ReadSeats(ctx, runtime.Paths)
			if err != nil {
				return err
			}
			target = ""
			for index := range seats {
				if seats[index].SeatID == seat {
					target = seats[index].SessionID
				}
			}
			if target == "" {
				return errors.New("its seat " + seat + " has no session yet")
			}
		}
		verbs := chatrouter.NewVerbs(&runtime, runner, env, warnings)
		result, err := verbs.Call(ctx, pfmchat.CallRequest{Target: target, Message: message},
			pfmchat.CallSender{AllowUnsigned: true})
		if err != nil {
			return err
		}
		return deliveryFault(result)
	}
}

// deliveryFault is nil for a message the chat has. crosschat answers one it could not hand over as queued, with no
// failure: a chat whose own crosschat program is gone never takes it.
func deliveryFault(result pfmchat.CallResult) error {
	switch {
	case result.Code != 0:
		return fmt.Errorf("not delivered: %s", result.Message)
	case result.Status != "delivered":
		return fmt.Errorf("%w: %s", errWaits, result.Message)
	}
	return nil
}
