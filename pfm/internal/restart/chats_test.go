package restart

import (
	"context"
	"errors"
	"slices"
	"testing"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// TestAChatUnitComesBackOnlyWhenHerdrCanRestoreIt: under --no-restore each
// chat is ended. Otherwise a chat no stop reaches is reloaded at its start, one
// Herdr can restore is left for the Herdr server stop and verified back after
// the start, and every other one is ended, the reason named.
func TestAChatUnitComesBackOnlyWhenHerdrCanRestoreIt(t *testing.T) {
	herdrChat := headless.Chat{
		Engine: pfmengine.Claude, Name: "native", ID: "sess-native", Backend: spawn.BackendHerdr, SeatID: "seat-1",
		Socket: "/run/herdr.sock", Pane: "w1:p2",
	}
	tmuxChat := headless.Chat{
		Engine: pfmengine.Codex,
		Name:   "builder",
		ID:     "sess-build",
		Socket: "pfm-cx-builder",
		Pane:   "%1",
	}
	otherServer := herdrChat
	otherServer.Socket = "/run/other.sock"
	const (
		ended   = "crosschat end: closes it and confirms it is gone; not brought back"
		left    = "left running until the restart's starts, which reload it"
		running = `{"server":{"running":true,"socket":"/run/herdr.sock"}}`
	)
	for _, row := range []struct {
		name          string
		noRestore     bool
		chat          headless.Chat
		onPath        bool
		lookErr       error
		status        string
		resume        bool
		resumeErr     error
		notRestorable string
		restorableErr error
		launched      bool
		stopHow       string
		notBack       string
		reloaded      bool
	}{
		{
			name: "no restore ends a Herdr chat", noRestore: true, chat: herdrChat, onPath: true, status: running,
			resume: true, stopHow: ended,
		},
		{name: "no restore ends a tmux chat", noRestore: true, chat: tmuxChat, stopHow: ended},
		{
			name: "a tmux chat", chat: tmuxChat, stopHow: left, reloaded: true,
		},
		{
			name: "herdr not on PATH", chat: herdrChat, resume: true, stopHow: left, reloaded: true,
		},
		{
			name: "herdr unresolvable", chat: herdrChat, lookErr: errors.New("permission denied"), resume: true,
			stopHow: ended, notBack: "the Herdr server could not be read: resolve herdr: permission denied",
		},
		{
			name: "herdr status unreadable", chat: herdrChat, onPath: true, status: "", resume: true, stopHow: ended,
			notBack: "the Herdr server could not be read: herdr status --json: exit 1: no socket",
		},
		{
			name: "no Herdr server", chat: herdrChat, onPath: true, resume: true, stopHow: left, reloaded: true,
			status: `{"server":{"running":false,"socket":""}}`,
		},
		{
			name: "another Herdr server", chat: otherServer, onPath: true, status: running, resume: true, stopHow: left,
			reloaded: true,
		},
		{
			name: "Herdr restore off", chat: herdrChat, onPath: true, status: running, resume: false, stopHow: ended,
			notBack: "Herdr's resume_agents_on_restore is off, so its pane would come back without the chat",
		},
		{
			name: "Herdr restore unreadable", chat: herdrChat, onPath: true, status: running,
			resumeErr: errors.New("parse config.toml: bare keys"), stopHow: ended,
			notBack: "whether Herdr resumes agents on restore could not be read: parse config.toml: bare keys",
		},
		{
			name: "seat cannot resume", chat: herdrChat, onPath: true, status: running, resume: true, stopHow: ended,
			notRestorable: "its seat seat-1 has an end pending", notBack: "its seat seat-1 has an end pending",
		},
		{
			name: "seat unreadable", chat: herdrChat, onPath: true, status: running, resume: true, stopHow: ended,
			restorableErr: errors.New("database is locked"),
			notBack:       "whether its seat can resume could not be read: database is locked",
		},
		{
			name: "brought back", chat: herdrChat, onPath: true, status: running, resume: true,
			stopHow: "left running: the Herdr server stop hangs up its pane, which Herdr keeps in its saved session " +
				"with its resume (the line pfm registered, or Herdr's own Claude resume)",
		},
		{
			name: "the chat that typed the restart brought back", chat: herdrChat, onPath: true, status: running,
			resume: true, launched: true,
			stopHow: "left running: the Herdr server stop hangs up its pane, which Herdr keeps in its saved session " +
				"with its resume (the line pfm registered, or Herdr's own Claude resume)",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			runner := &hostRunner{
				paths:   map[string]string{},
				lookErr: map[string]error{"herdr": row.lookErr},
				handle: func([]string) (deps.RunResult, error) {
					if row.status == "" {
						return exitWith(1, "no socket")
					}
					return answer(row.status)
				},
			}
			if row.onPath {
				runner.paths["herdr"] = "/opt/bin/herdr"
			}
			planned := pfmchat.RestartSeatHost{PID: 41, Start: 7, Birth: 3}
			fleet := &fakeFleet{
				chats:         []headless.Chat{row.chat},
				notRestorable: map[string]string{row.chat.ID: row.notRestorable},
				restorableErr: map[string]error{row.chat.ID: row.restorableErr},
				hosts:         map[string]pfmchat.RestartSeatHost{row.chat.ID: planned},
			}
			dependencies := testDeps(t, runner, newKernel(), fleet)
			dependencies.NoRestore = row.noRestore
			dependencies.ResumeOnRestore = func() (bool, error) { return row.resume, row.resumeErr }
			if row.launched {
				dependencies.LaunchedFrom = chatAddress{Socket: row.chat.Socket, Pane: row.chat.Pane}
			}
			finder := &discoverer{deps: dependencies}
			finder.findChats(context.Background())
			if len(finder.plan.Units) != 1 {
				t.Fatalf("plan holds %d units, want the one chat", len(finder.plan.Units))
			}
			unit := &finder.plan.Units[0]
			found := "fleet scan: tmux socket pfm-cx-builder pane %1"
			if row.chat.Backend == spawn.BackendHerdr {
				found = "fleet scan: Herdr seat seat-1"
			}
			if row.launched {
				found += " (the chat that typed pfm restart)"
			}
			if unit.FoundBy != found {
				t.Fatalf("found by %q, want %q", unit.FoundBy, found)
			}
			want := row.stopHow
			if row.notBack != "" {
				want += ": " + row.notBack
			}
			if unit.StopHow != want || unit.Chat.NotBack != row.notBack {
				t.Fatalf("stop = %q, not back = %q\nwant %q, %q", unit.StopHow, unit.Chat.NotBack, want, row.notBack)
			}
			stopped, err := unit.Stop(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if row.reloaded {
				if stopped != "left running for its reload" || len(fleet.ended) != 0 || len(fleet.reloaded) != 0 ||
					!unit.restarts() || !unit.StartsTogether {
					t.Fatalf("a reloaded chat's stop %q, ended %v, reloaded %v, unit %+v",
						stopped, fleet.ended, fleet.reloaded, unit)
				}
				wantStarted := "reload scheduled (not verified: a Herdr pane's process is not read)"
				if row.chat.Backend != spawn.BackendHerdr {
					wantStarted = "reloaded: the pane runs pid 101, not 100"
				}
				started, err := unit.Start(context.Background())
				if err != nil || started != wantStarted || !slices.Equal(fleet.reloaded, []string{row.chat.ID}) {
					t.Fatalf("reload start = %q, %v, reloaded %v; want %q", started, err, fleet.reloaded, wantStarted)
				}
				return
			}
			if row.stopHow == left || row.stopHow != ended {
				wantStart := "Herdr restores pane w1:p2 and runs its resume, which reaches pfm chat open --restored; " +
					"verified: seat seat-1 reads live on /run/herdr.sock with a new running seat host"
				if stopped != "left running for the Herdr server stop" || len(fleet.ended) != 0 ||
					!unit.restarts() || unit.StartHow != wantStart || unit.Before != "live in Herdr pane w1:p2" {
					t.Fatalf("a chat brought back: stop %q, ended %v, restarts %v, start %q, before %q",
						stopped, fleet.ended, unit.restarts(), unit.StartHow, unit.Before)
				}
				// Its start judges it back against the seat host its seat named at plan time.
				started, err := unit.Start(context.Background())
				if err != nil || started != "live again: seat seat-1 live" ||
					!slices.Equal(fleet.before, []pfmchat.RestartSeatHost{planned}) {
					t.Fatalf("a chat brought back: start %q, %v, polled with host %+v; want %q, host %+v",
						started, err, fleet.before, "live again: seat seat-1 live", planned)
				}
				return
			}
			if stopped != "ended" || !slices.Equal(fleet.ended, []string{row.chat.ID}) || unit.restarts() {
				t.Fatalf("an ended chat: stop %q, ended %v, restarts %v", stopped, fleet.ended, unit.restarts())
			}
		})
	}
}

// TestAReloadIsDoneOnlyOnceThePaneRunsANewProcess: a refused reload and a pane
// that keeps its process are failures, never a chat brought back.
func TestAReloadIsDoneOnlyOnceThePaneRunsANewProcess(t *testing.T) {
	chat := headless.Chat{Engine: pfmengine.Codex, ID: "sess-build", Socket: "pfm-cx-builder", Pane: "%1"}
	for _, row := range []struct {
		name      string
		reloadErr error
		pidErr    error
		keepsPID  bool
		want      string
	}{
		{name: "refused", reloadErr: errors.New("the chat has a draft"), want: "the chat has a draft"},
		{name: "panes unreadable", pidErr: errors.New("no server"), want: "read its pane's process before the reload: no server"},
		{
			name: "same process", keepsPID: true,
			want: "reload scheduled, but its pane still runs pid 100 after 1m30s; reopen it by hand: pfm chat open sess-build",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			fleet := &fakeFleet{
				reloadErr: map[string]error{chat.ID: row.reloadErr},
				pidErr:    row.pidErr,
				keepsPID:  row.keepsPID,
			}
			wait := &chatWait{tools: serviceTools{clock: newTickClock()}, fleet: fleet}
			started, err := wait.reload(context.Background(), chat)
			if started != "" || err == nil || err.Error() != row.want {
				t.Fatalf("reload = %q, %v; want error %q", started, err, row.want)
			}
		})
	}
}
