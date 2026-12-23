package hookentry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// seatGoneDeps are the chat rig's seams with the real tmux door over a tmux
// that exits 1 with stderr; expired runs it past the hook's deadline instead.
func seatGoneDeps(t *testing.T, rig *chatRig, stderr string, expired bool) herdrDeps {
	t.Helper()
	runner := testjail.TmuxRunner(deps.RunResult{ExitCode: 1, Stderr: []byte(stderr + "\n")})
	door := rig.jail.deps(rig.env, &rig.clock)
	door.tmux = func(ctx context.Context, socket string, args ...string) (string, error) {
		if expired {
			ctx = testwait.Expired()
		}
		return runTmuxForHerdr(pfmtmux.WithClientRunner(ctx, runner), socket, args...)
	}
	door.logInfo = func(session string, at time.Time, message string) error {
		return herdr.AppendInfo(rig.jail.lockDir, session, at, message)
	}
	return door
}

// seatGoneRows are the rows of the rig's reporter logs without their stamps.
func seatGoneRows(rig *chatRig) string {
	var rows strings.Builder
	for _, session := range []string{herdrNoSession, "cc-1", "s1"} {
		for line := range strings.Lines(rig.jail.logged(session)) {
			_, row, _ := strings.Cut(line, "\t")
			rows.WriteString(row)
		}
	}
	return rows.String()
}

// A verb whose chat server does not run ends on one INFO row; every other tmux
// failure is a reporter error.
func TestHerdrStateNamesAGoneSeatAndKeepsEveryOtherTmuxFailure(t *testing.T) {
	const (
		notRunning = "no server running on " + rigSocket
		noSocket   = "error connecting to " + rigSocket + " (No such file or directory)"
		denied     = "error connecting to " + rigSocket + " (Permission denied)"
		readStored = "read @pfm_herdr of cc-1: tmux show-options -qv -t cc-1 @pfm_herdr: "
		readPane   = "read tmux session of %0: tmux display-message -p -t %0 #{session_name} #{pane_pid}: "
		readStart  = "read the session start of tmux pane %0: tmux display-message -p -t %0 #{session_created}: "
		gone       = "no tmux server on socket: "
	)
	for _, tc := range []struct {
		name, event, stderr string
		expired             bool
		want                string
	}{
		{name: "detach", event: "detach", stderr: notRunning, want: "INFO\tpfm internal herdr-state detach: seat gone: " + readStored + gone + notRunning + "\n"},
		{name: "sync", event: "sync", stderr: notRunning, want: "INFO\tpfm internal herdr-state sync: seat gone: " + readStored + gone + notRunning + "\n"},
		{name: "attach, socket file removed", event: "attach", stderr: noSocket, want: "INFO\tpfm internal herdr-state attach: seat gone: " + readStored + gone + noSocket + "\n"},
		{name: "end, both reads", event: "end", stderr: notRunning, want: "INFO\tpfm internal herdr-state end: seat gone: " + readPane + gone + notRunning + " " + readStart + gone + notRunning + "\n"},
		{name: "working", event: "working", stderr: notRunning, want: "INFO\tpfm internal herdr-state working: seat gone: " + readPane + gone + notRunning + "\n"},
		{name: "permission denied", event: "detach", stderr: denied, want: "pfm internal herdr-state detach: " + readStored + "exit status 1: " + denied + " (fail-open)\n"},
		{name: "live server without the session", event: "sync", stderr: "can't find session: cc-1", want: "pfm internal herdr-state sync: " + readStored + "exit status 1: can't find session: cc-1 (fail-open)\n"},
		{name: "silent exit", event: "detach", want: "pfm internal herdr-state detach: " + readStored + "exit status 1: (fail-open)\n"},
		{name: "no answer in time", event: "detach", expired: true, want: "pfm internal herdr-state detach: " + readStored + "context deadline exceeded: (fail-open)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newChatRig(t)
			door := seatGoneDeps(t, rig, tc.stderr, tc.expired)
			args := []string{tc.event}
			switch tc.event {
			case "end":
				home := t.TempDir()
				door.seatPaths = &paths.Values{Home: home, StateDB: filepath.Join(home, "pfm.db")}
			case "working":
			default:
				args = append(args, "--socket", rigSocket, "--session", "cc-1")
			}
			var stderr bytes.Buffer
			rc := reportToHerdr(args, strings.NewReader(`{"session_id":"s1"}`), &stderr, door)
			if got := seatGoneRows(rig); rc != 0 || got != tc.want {
				t.Fatalf(
					"rc=%d rows in %s =\n%q\nwant 0 and\n%q\nstderr %s",
					rc,
					rig.jail.lockDir,
					got,
					tc.want,
					&stderr,
				)
			}
		})
	}
}

// The detached processes a hook leaves behind end at once, with no row, when
// the chat's server is gone.
func TestHerdrStateDetachedProcessesEndWithAGoneSeat(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(rig *chatRig, door herdrDeps, stderr *bytes.Buffer, wait func()) int
	}{
		{name: "settle", run: func(_ *chatRig, door herdrDeps, stderr *bytes.Buffer, wait func()) int {
			return settleHerdrStateWithWait([]string{
				herdrSettleTmux, "500", `{"state":"idle","session_id":"s1"}`, `{"session_id":"s1"}`,
				"--engine", "claude", "--socket", rigSocket, "--session", "cc-1", "idle",
			}, stderr, door, wait)
		}},
		{name: "agents watch", run: func(rig *chatRig, door herdrDeps, stderr *bytes.Buffer, wait func()) int {
			recorder := &herdrReporter{deps: door, stderr: stderr}
			if err := recorder.writeActivity("s1", herdrActivity{
				Stored:     herdrStored{State: "working", SessionID: "s1", MainStoppedAt: 7, Agents: map[string]bool{"a": true}},
				TmuxSocket: rigSocket, TmuxSession: "cc-1",
			}); err != nil {
				rig.t.Fatal(err)
			}
			rig.clock += int64(2 * herdrAgentLease)
			return watchHerdrAgentsWithWait([]string{"s1", "7"}, stderr, door, wait)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newChatRig(t)
			door := seatGoneDeps(t, rig, "no server running on "+rigSocket, false)
			var stderr bytes.Buffer
			rc := tc.run(rig, door, &stderr, func() {
				t.Fatalf("retries against a gone server; rows in %s: %q", rig.jail.lockDir, seatGoneRows(rig))
			})
			// An expired watch drops its agents although the pane's state is gone.
			reader := &herdrReporter{deps: door, stderr: &stderr}
			if state, err := reader.readActivity("s1"); err != nil || state.Stored.Agents != nil {
				t.Fatalf("activity of s1 = %+v, %v; want no agents left", state.Stored, err)
			}
			if rows := seatGoneRows(rig); rc != 0 || rows != "" || stderr.String() != "" {
				t.Fatalf("rc=%d rows in %s = %q stderr=%q, want a quiet exit 0", rc, rig.jail.lockDir, rows, &stderr)
			}
		})
	}
}

// A fault joined to a gone seat keeps its own error row, alone.
func TestHerdrStateKeepsAFaultBesideAGoneSeat(t *testing.T) {
	rig := newChatRig(t)
	reporter := &herdrReporter{
		deps:    seatGoneDeps(t, rig, "no server running on "+rigSocket, false),
		stderr:  io.Discard,
		options: herdrOptions{engine: pfmengine.Claude, event: herdr.EventEnd, socket: rigSocket},
	}
	_, gone := reporter.readState(t.Context(), "cc-1")
	fault := errors.New("close tmux seat state: disk full")
	reporter.failOpen(herdrPayload{}, errors.Join(errors.Join(gone, nil), errors.Join(fault, gone)))
	if got, want := seatGoneRows(
		rig,
	), "pfm internal herdr-state end: close tmux seat state: disk full (fail-open)\n"; got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}
