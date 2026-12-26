package chatrouter

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// Line is the shell line that hands a terminal to an opened chat: its window's attach line, or the chat itself
// in this very pane; "" for a chat already brought in front.
func (opened Opened) Line(values paths.Values) string {
	if opened.line != "" {
		return opened.line
	}
	if len(opened.Run) > 0 {
		words := append([]string{"exec", "env", "-C", opened.Dir}, opened.Env...)
		return quoteWords(append(words, opened.Run...))
	}
	return shownLine(opened.Attach, opened.Seat, values)
}

// Line is Opened.Line for a chat New started.
func (born Born) Line(values paths.Values) string {
	return Opened{Attach: born.Attach, Seat: born.Seat, Run: born.Run, Dir: born.Dir, Env: born.Env}.Line(values)
}

// HerdrLocation says where a chat opened in Herdr sits, "" for one in tmux.
func (opened Opened) HerdrLocation() string {
	if opened.Seat.Backend != spawn.BackendHerdr {
		return ""
	}
	return spawn.HerdrLocation(fleetdb.Seat{
		Name: opened.Name, HerdrSocket: opened.Seat.SocketPath, HerdrPane: opened.Seat.Pane,
	})
}

// AgentWhere says where an Opened.Agent runs, after its name.
const AgentWhere = "runs as a Claude background agent, in no terminal"

// SwitchedLine tells a person who switched to target what became of the chat: in front, or running where they reach it.
func (opened Opened) SwitchedLine(target string) string {
	reach := "reach it with pfm chat open " + target
	if opened.Agent {
		return opened.Name + " " + AgentWhere + "\t" + reach
	}
	where := cmp.Or(opened.HerdrLocation(), "tmux socket "+filepath.Base(opened.Seat.SocketPath))
	if len(opened.Attach) == 0 {
		return fmt.Sprintf("switched to %s\t%s", opened.Name, where)
	}
	return fmt.Sprintf("opened %s detached\t%s; %s", opened.Name, where, reach)
}

// shownLine is the shell line that shows a chat's window: attach, crosschat's command for it, in the form
// pfm's own doors run a tmux client in.
func shownLine(attach []string, seat chat.CallTarget, values paths.Values) string {
	switch {
	case len(attach) == 0:
		return ""
	case seat.Backend != spawn.BackendTmux:
		return quoteWords(attach)
	case filepath.Dir(seat.SocketPath) == filepath.Clean(values.TmuxDir):
		return action.AttachLine(filepath.Base(seat.SocketPath), seat.Pane)
	}
	return "TMUX= " + quoteWords(attach)
}

func quoteWords(words []string) string {
	quoted := make([]string, len(words))
	for index, word := range words {
		quoted[index] = cmdparse.Quote(word)
	}
	return strings.Join(quoted, " ")
}

// ChatRow is one running chat of `crosschat ls --json` with the terminal it shows in, {kind}:{socket}:{pane}.
type ChatRow struct {
	Address   string `json:"address"`
	ChatID    string `json:"chat_id"`
	SessionID string `json:"session_id"`
	Engine    string `json:"engine"`
	Terminal  string `json:"terminal"`
	Name      string `json:"name"`
	Unnamed   bool   `json:"unnamed"` // Name is made up, never a title
	Directory string `json:"directory"`
	Home      string `json:"home"`
}

// inTerminal is the running chats of one terminal server, by its socket path and, unless "", pane.
func (verbs Verbs) inTerminal(ctx context.Context, server *conn, socket, pane string) ([]ChatRow, error) {
	answer, err := server.ask(ctx, newRequest("ls", map[string]any{flagJSON: true}))
	if err != nil {
		return nil, err
	}
	if answer.Exit != 0 {
		return nil, errors.New(failureLine(answer.Text))
	}
	var listing struct {
		Chats []ChatRow `json:"chats"`
	}
	if err := json.Unmarshal(answer.JSON, &listing); err != nil {
		return nil, fmt.Errorf("read crosschat ls --json: %w", err)
	}
	return slices.DeleteFunc(listing.Chats, func(row ChatRow) bool {
		seat := seatOf(row.Terminal)
		if seat.SocketPath == "" || seat.SocketPath != socket {
			return true
		}
		return pane != "" && seat.Pane != pane && verbs.seat(ctx, row.Terminal).Pane != pane
	}), nil
}

// RestoredStart resumes a restored pane's chat in that pane, on the account it ran under.
func (verbs Verbs) RestoredStart() chat.RestoredStart {
	return func(ctx context.Context, session string, choice spawn.BackendChoice) (string, error) {
		router, err := LocateCrosschat(verbs.Env, verbs.Runner)
		if err != nil {
			return "", err
		}
		server, err := router.connect(ctx)
		if err != nil {
			return "", err
		}
		row, engine, err := verbs.stored(ctx, server, session)
		server.close()
		if err != nil {
			return "", err
		}
		account, cache1H, err := verbs.LaunchedAs(ctx, engine, session, row.Home)
		if err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm chat open: %v\n", err)
		}
		under := Under{Account: account, Cache1H: cache1H, Here: &choice}
		opened, err := verbs.OpenUnder(ctx, "restored", session, under)
		launchnotice.Print(verbs.Warnings, "pfm chat open", opened.Warnings)
		if err != nil {
			return "", err
		}
		return opened.Line(verbs.Runtime.Paths), nil
	}
}
