package restart

import (
	"context"
	"fmt"
	"sort"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// chatBackWithin bounds the wait for every chat the restart brings back: one
// deadline all of them share, counted from the first wait, which starts once
// the Herdr server is up again. Each resume starts its engine afresh, and a
// chat reads back only once its new seat host outlived chat.SeatStartWindow,
// so a seat host born by the 90 s mark gets that window on top.
const chatBackWithin = 90*time.Second + pfmchat.SeatStartWindow

// Fleet is the chat roster the restart reloads, ends or leaves to Herdr: every live chat,
// the sockets the scan could not read (with why), the end of one chat,
// confirmed, why a Herdr chat's seat could not resume after its server
// restarts ("" when it can) with the seat host its seat names now, and
// whether a chat is live again on the Herdr server at socket under a seat
// host other than before, with what was seen.
type Fleet interface {
	Live(ctx context.Context) (chats []headless.Chat, unreadable map[string]string, err error)
	End(ctx context.Context, chat headless.Chat) error
	// Reload restarts chat in its pane, at once; PanePID is the process its tmux pane runs.
	Reload(ctx context.Context, chat headless.Chat) error
	PanePID(ctx context.Context, chat headless.Chat) (int, error)
	Restorable(ctx context.Context, chat headless.Chat) (why string, host pfmchat.RestartSeatHost, err error)
	Back(ctx context.Context, chat headless.Chat, socket string, before pfmchat.RestartSeatHost) (
		back bool, seen string, err error)
}

// findChats is the chats family: every live Claude, Codex and OpenCode chat
// the fleet scan sees, the launching chat last. A socket the scan could not
// read is a failed find, named.
func (finder *discoverer) findChats(ctx context.Context) {
	if finder.deps.Fleet == nil {
		finder.failed(FamilyChats, fmt.Errorf("no fleet to scan"))
		return
	}
	chats, unreadable, err := finder.deps.Fleet.Live(ctx)
	if err != nil {
		finder.failed(FamilyChats, fmt.Errorf("fleet scan: %w", err))
		return
	}
	sort.SliceStable(chats, func(left, right int) bool {
		return !finder.deps.LaunchedFrom.holds(chats[left]) && finder.deps.LaunchedFrom.holds(chats[right])
	})
	finder.found(
		FamilyChats,
		fmt.Sprintf("%d live chat(s) — fleet scan of every tmux socket and Herdr seat", len(chats)),
	)
	sockets := make([]string, 0, len(unreadable))
	for socket := range unreadable {
		sockets = append(sockets, socket)
	}
	sort.Strings(sockets)
	for _, socket := range sockets {
		finder.failed(FamilyChats, fmt.Errorf("tmux socket %s could not be read, its chats are unknown: %s",
			socket, unreadable[socket]))
	}
	wait := &chatWait{
		tools: serviceTools{runner: finder.deps.Runner, clock: finder.deps.Clock},
		fleet: finder.deps.Fleet,
		herdr: &finder.herdrStarted,
	}
	for index := range chats {
		finder.plan.Units = append(finder.plan.Units, finder.chatUnit(ctx, chats[index], wait))
	}
}

// chatUnit is one chat's step. Unless the restart runs --no-restore: a chat
// the Herdr server stop does not hang up (tmux, another Herdr server, none
// restarting) is reloaded in its pane once the services are back; a chat Herdr
// can restore is left running, since Herdr keeps the pane in its saved session
// with its resume (the line pfm registered or Herdr's own Claude resume, which
// pfm's launcher turns into the same restored open), and its start verifies the
// restored pane resumed it. Every other chat is ended, named with why it does
// not come back.
func (finder *discoverer) chatUnit(ctx context.Context, chat headless.Chat, wait *chatWait) Unit {
	engine := string(chat.Engine)
	if descriptor, err := pfmengine.Lookup(chat.Engine); err == nil {
		engine = descriptor.LongName
	}
	name := chat.Name
	if name == "" {
		name = "(unnamed)"
	}
	found := "fleet scan: tmux socket " + chat.Socket + " pane " + chat.Pane
	if chat.Backend == spawn.BackendHerdr {
		found = "fleet scan: Herdr seat " + chat.SeatID
	}
	if finder.deps.LaunchedFrom.holds(chat) {
		found += " (the chat that typed pfm restart)"
	}
	fleet := finder.deps.Fleet
	report := &ChatReport{Engine: engine, Name: name, SessionID: chat.ID}
	unit := Unit{
		Family:  FamilyChats,
		Name:    fmt.Sprintf("%s %s session %s", engine, name, chat.ID),
		FoundBy: found,
		StopHow: "crosschat end: closes it and confirms it is gone; not brought back",
		Stop: func(ctx context.Context) (string, error) {
			if err := fleet.End(ctx, chat); err != nil {
				return "", err
			}
			return "ended", nil
		},
		Chat: report,
		// The chat that typed the restart ends last, once the others have.
		StopsAlone: finder.deps.LaunchedFrom.holds(chat),
	}
	if finder.deps.NoRestore {
		return unit
	}
	why, untouched, before := finder.notBack(ctx, chat)
	if untouched {
		unit.StopHow = "left running until the restart's starts, which reload it"
		unit.Stop = func(context.Context) (string, error) { return "left running for its reload", nil }
		unit.StartHow = "crosschat reload --force restarts it in its pane; verified: the pane runs a new process"
		if chat.Backend == spawn.BackendHerdr {
			unit.StartHow = "crosschat reload --force restarts it in its pane; scheduled, not verified"
		}
		unit.Start = func(ctx context.Context) (string, error) { return wait.reload(ctx, chat) }
		unit.StartsTogether = !unit.StopsAlone
		return unit
	}
	if report.NotBack = why; why != "" {
		unit.StopHow += ": " + why
		return unit
	}
	socket := chat.Socket
	unit.Before = "live in Herdr pane " + chat.Pane
	unit.StopHow = "left running: the Herdr server stop hangs up its pane, which Herdr keeps in its saved session " +
		"with its resume (the line pfm registered, or Herdr's own Claude resume)"
	unit.StartHow = fmt.Sprintf("Herdr restores pane %s and runs its resume, which reaches pfm chat open --restored; "+
		"verified: seat %s reads live on %s with a new running seat host", chat.Pane, chat.SeatID, socket)
	unit.Stop = func(context.Context) (string, error) { return "left running for the Herdr server stop", nil }
	unit.Start = func(ctx context.Context) (string, error) { return wait.back(ctx, chat, socket, before) }
	return unit
}

// notBack is why the Herdr server stop would not bring chat back, "" when it
// would, with the seat host its seat names now: the one that stop ends.
// untouched says the stop does not reach the chat at all, so it is reloaded. A
// read that failed is named as the reason: the chat is then ended, never left
// to a restore no one proved.
func (finder *discoverer) notBack(ctx context.Context, chat headless.Chat) (
	why string, untouched bool, host pfmchat.RestartSeatHost,
) {
	none := pfmchat.RestartSeatHost{}
	if chat.Backend != spawn.BackendHerdr {
		return "", true, none
	}
	look := finder.lookHerdr(ctx)
	switch {
	case look.err != nil:
		return "the Herdr server could not be read: " + stepLine(look.err.Error()), false, none
	case look.binary == "" || !look.status.Running || chat.Socket != look.status.Socket:
		return "", true, none
	}
	if why := finder.resumeWhy(); why != "" {
		return why, false, none
	}
	why, host, err := finder.deps.Fleet.Restorable(ctx, chat)
	if err != nil {
		return "whether its seat can resume could not be read: " + stepLine(err.Error()), false, none
	}
	return why, false, host
}

// resumeWhy reads Herdr's resume_agents_on_restore once per plan: why no
// Herdr chat comes back, "" when Herdr resumes each restored pane's agent.
func (finder *discoverer) resumeWhy() string {
	if finder.resume != nil {
		return *finder.resume
	}
	on, err := false, fmt.Errorf("no reader of Herdr's config")
	if finder.deps.ResumeOnRestore != nil {
		on, err = finder.deps.ResumeOnRestore()
	}
	why := ""
	switch {
	case err != nil:
		why = "whether Herdr resumes agents on restore could not be read: " + stepLine(err.Error())
	case !on:
		why = "Herdr's resume_agents_on_restore is off, so its pane would come back without the chat"
	}
	finder.resume = &why
	return why
}
