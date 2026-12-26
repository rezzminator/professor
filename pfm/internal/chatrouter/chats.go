package chatrouter

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// PaneFacts is what tmux knows of a pane and crosschat does not.
type PaneFacts struct {
	Session string
	PID     int
}

// ChatsRequest selects the running chats to list. Repo, a repository root, keeps the chats of that
// repository; RepoName those of any repository directory of that name. Killed lists the hidden chats in
// place of the running ones. "" and false keep every running chat.
type ChatsRequest struct {
	Repo, RepoName string
	Killed         bool
	Ended          bool // the ended chats beside the running ones
	Lost           bool // the chats that ended with their Herdr pane beside the running ones
}

// Listed is one chat of the listing, crosschat's row with pfm's columns joined.
type Listed struct {
	Name, Address, ChatID, SessionID string
	Engine                           pfmengine.ID
	State, Directory, Home, Model    string
	LastPrompt                       string
	Seat                             chat.CallTarget
	// Session is the tmux session name, else the socket's name; in Herdr the chat's; "" without a terminal.
	Session  string
	Presence string
	Killed   bool
	LostNote string
}

// Chats is a listing: its rows, how many running chats the repository scope left out (Elsewhere), how many
// a kill hid (KilledCount, 0 when they are the rows), and what could not be read (Warnings), which never reads as absence.
type Chats struct {
	Rows                   []Listed
	Elsewhere, KilledCount int
	Warnings               []string
}

// chatListing is what `crosschat ls --json` answers.
type chatListing struct {
	Chats       []listedFacts `json:"chats"`
	KilledCount int           `json:"killed_count"`
}

type listedFacts struct {
	chatFacts
	Home     string `json:"home"`
	KilledAt int64  `json:"killed_at"`
}

func listChats(ctx context.Context, server *conn, flags map[string]any) (chatListing, error) {
	var listing chatListing
	answer, err := words(ctx, server, newRequest("ls", flags))
	if err != nil {
		return listing, err
	}
	if err := json.Unmarshal(answer.JSON, &listing); err != nil {
		return listing, fmt.Errorf("read crosschat ls --json: %w", err)
	}
	return listing, nil
}

// deliberateEnds: the end reasons of `end`, `kill` and `reload --new`; a chat pfm's restart ended stays listed.
var deliberateEnds = []string{stateEnded, keyKilled, "replaced"}

// lostSeats is the Herdr presence of each seat no running chat holds, by session id: the chat went with its
// pane or its server and never ended.
func lostSeats(held []fleetdb.Seat, running []listedFacts) map[string]string {
	lost := map[string]string{}
	for index := range held {
		seat := &held[index]
		if seat.Backend != spawn.BackendHerdr || seat.SessionID == "" || seat.EndPending {
			continue
		}
		state := "LOST" // a live seat too: nothing marked it before its server went
		if seat.State != "live" {
			state = strings.ToUpper(seat.State)
		}
		lost[seat.SessionID] = strings.TrimSpace(fmt.Sprintf("HERDR %s %s: %s", state, seat.HerdrSocket, seat.LostNote))
	}
	for index := range running {
		if running[index].State != stateEnded {
			delete(lost, running[index].SessionID)
		}
	}
	return lost
}

// Chats lists this machine's chats.
func (verbs Verbs) Chats(ctx context.Context, request ChatsRequest) (Chats, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return Chats{}, err
	}
	defer server.close()
	flags := map[string]any{flagJSON: true}
	if request.Killed {
		flags[keyKilled], flags[keyUncapped] = true, true
	}
	if request.Ended {
		flags["all"], flags[keyUncapped] = true, true
	}
	listing, err := listChats(ctx, server, flags)
	if err != nil {
		return Chats{}, err
	}
	var out Chats
	lost := map[string]string{}
	if request.Lost && verbs.Seats != nil {
		held, err := verbs.Seats(ctx)
		if err != nil {
			out.Warnings = append(out.Warnings, fmt.Sprintf("read the lost chats: %v", err))
		}
		lost = lostSeats(held, listing.Chats)
	}
	if len(lost) > 0 { // a lost chat's record is found however old
		flags["all"], flags[keyUncapped] = true, true
		if listing, err = listChats(ctx, server, flags); err != nil {
			return Chats{}, err
		}
	}
	if !request.Killed {
		out.KilledCount = listing.KilledCount
	}
	roots := map[string]string{}
	panes := map[string]map[string]PaneFacts{}
	herdrShown := map[string]map[string]HerdrPane{}
	var seats []herdr.Seat
	var tmuxRows []int
	stopped := map[string]bool{} // tmux sockets whose server ended since crosschat listed their chat
	for index := range listing.Chats {
		row := &listing.Chats[index]
		killed := row.KilledAt != 0
		loss, isLost := lost[row.SessionID]
		isLost = isLost && row.State == stateEnded &&
			(strings.HasSuffix(loss, chat.RestartNote) || !slices.Contains(deliberateEnds, row.EndReason))
		if !request.Killed && !request.Ended && !isLost && row.State == stateEnded {
			continue
		}
		if !request.Killed && killed {
			continue
		}
		root, found := roots[row.Directory]
		if !found && (request.Repo != "" || request.RepoName != "") {
			root = gitroot.RepoRoot(row.Directory)
			roots[row.Directory] = root
		}
		if request.Repo != "" && root != request.Repo {
			out.Elsewhere++
			continue
		}
		if request.RepoName != "" && filepath.Base(root) != request.RepoName {
			continue
		}
		listed := Listed{
			Name: row.name(), Address: row.Address, ChatID: row.ChatID, SessionID: row.SessionID,
			Engine: pfmEngine(row.Engine), State: state(row.State), Directory: row.Directory, Home: row.Home,
			Model: row.Model, LastPrompt: strings.Join(strings.Fields(row.LastPrompt), " "),
			Killed: killed, LostNote: lostNote(row.chatFacts),
		}
		if row.State != stateEnded { // the terminal of an ended chat is gone or another's
			listed.Seat = seatOf(row.Terminal)
		}
		if socket := listed.Seat.SocketPath; !isLost && listed.Seat.Backend == terminalTmux {
			if _, asked := panes[socket]; !asked {
				known, err := verbs.Panes(ctx, socket)
				if stopped[socket] = gather.TmuxServerGone(err); err != nil && !stopped[socket] {
					out.Warnings = append(
						out.Warnings,
						fmt.Sprintf("read the tmux session of %s: %v", listed.Name, err),
					)
				}
				panes[socket] = known
			}
			if stopped[socket] { // its chat ended with it
				if !request.Ended && !request.Killed {
					continue
				}
				listed.State, listed.Seat = state(stateEnded), chat.CallTarget{}
			}
		}
		switch {
		case isLost:
			listed.Session, listed.Presence = listed.Name, loss
		case listed.Seat.Backend == terminalTmux:
			socket := listed.Seat.SocketPath
			pane := panes[socket][listed.Seat.Pane]
			listed.Session = pane.Session
			if listed.Session == "" {
				listed.Session = filepath.Base(socket)
			}
			seat := herdr.Seat{SocketPath: socket, Session: pane.Session, Pane: listed.Seat.Pane, Name: listed.Name}
			if pane.PID > 0 {
				seat.PanePIDs = []int{pane.PID}
			}
			seats, tmuxRows = append(seats, seat), append(tmuxRows, len(out.Rows))
		case listed.Seat.Backend == spawn.BackendHerdr:
			socket := listed.Seat.SocketPath
			listed.Session, listed.Presence = listed.Name, "native"
			shown, asked := herdrShown[socket]
			if !asked && verbs.HerdrPanes != nil {
				if shown, err = verbs.HerdrPanes(ctx, socket); err != nil {
					out.Warnings = append(out.Warnings, fmt.Sprintf("read the Herdr panes of %s: %v", socket, err))
				}
				herdrShown[socket] = shown
			}
			pane := shown[listed.Seat.Pane]
			listed.Seat.Pane, listed.State = cmp.Or(pane.ID, listed.Seat.Pane), pane.stateIn(listed.State)
		default:
			seats, tmuxRows = append(seats, herdr.Seat{Name: listed.Name}), append(tmuxRows, len(out.Rows))
		}
		out.Rows = append(out.Rows, listed)
	}
	if verbs.Presence != nil {
		for index, presence := range verbs.Presence(ctx, seats) {
			out.Rows[tmuxRows[index]].Presence = presence
		}
	}
	return out, nil
}
