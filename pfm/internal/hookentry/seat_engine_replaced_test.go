package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// fakeSeatCrosschat hands the seat engine a crosschat that answers every call with answer.
func fakeSeatCrosschat(t *testing.T, answer func(chatrouter.FakeCall) chatrouter.FakeAnswer) {
	t.Helper()
	idleProcessClock(t) // the question's bound never passes
	bin := filepath.Join(t.TempDir(), "crosschat")
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	fake := &chatrouter.FakeCrosschat{Answer: answer}
	previous := seatHostCrosschat
	t.Cleanup(func() { seatHostCrosschat = previous })
	seatHostCrosschat = func() (paths.Env, deps.Runner) {
		return &paths.MapEnv{Values: map[string]string{chatrouter.EnvBin: bin}}, fake.Runner(bin, &deps.FakeRunner{})
	}
}

// `reload --new` closes the pane of the chat it replaced and Herdr kills that pane's host before it can retire
// its seat: the next start on the server does, on crosschat's word that the chat ended replaced.
func TestSeatEngineRetiresTheSeatOfAReplacedChat(t *testing.T) {
	row := func(session, state, reason string) map[string]any {
		return map[string]any{"session_id": session, "state": state, "end_reason": reason}
	}
	listing := func(rows ...map[string]any) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": rows}}
	}
	replaced := listing(row("chat-old", "ended", "replaced"))
	for _, tc := range []struct {
		name       string
		answer     chatrouter.FakeAnswer
		old        func(*fleetdb.Seat)
		hostRuns   bool
		notAsked   bool
		second     bool // a second seat of a dead host, whose chat ended another way
		wantKept   bool
		wantStderr string
	}{
		{name: "reload --new replaced the chat", answer: replaced},
		{name: "a restored seat marked lost", answer: replaced, old: func(seat *fleetdb.Seat) { seat.State = "lost" }},
		{name: "the pane closed under a running chat", answer: listing(row("chat-old", "idle", "")), wantKept: true},
		{name: "the chat ended another way", answer: listing(row("chat-old", "ended", "other")), wantKept: true},
		{
			name: "a running chat holds the session of a replaced one", wantKept: true,
			answer: listing(row("chat-old", "ended", "replaced"), row("chat-old", "idle", "")),
		},
		{
			name: "two seats of dead hosts are one question", second: true,
			answer: listing(row("chat-old", "ended", "replaced"), row("chat-second", "ended", "other")),
		},
		{
			name:     "crosschat lists no such chat",
			answer:   listing(),
			wantKept: true,
		},
		{
			name:     "crosschat cannot say",
			answer:   chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: the registry is locked"},
			wantKept: true,
			wantStderr: "pfm internal seat-engine: ask which chats were replaced, " +
				"seats kept: the registry is locked\n",
		},
		{name: "its host still runs", answer: replaced, hostRuns: true, notAsked: true, wantKept: true},
		{
			name: "a seat of another Herdr server", answer: replaced, notAsked: true, wantKept: true,
			old: func(seat *fleetdb.Seat) { seat.HerdrSocket = "/fixture/other.sock" },
		},
		{
			name: "a seat that names no chat", answer: replaced, notAsked: true, wantKept: true,
			old: func(seat *fleetdb.Seat) { seat.SessionID = "" },
		},
		{
			name: "a seat no host ever bound", answer: replaced, notAsked: true, wantKept: true,
			old: func(seat *fleetdb.Seat) { seat.SeatHostPID, seat.SeatHostStart = 0, 0 },
		},
		{
			name: "a seat an end already owns", answer: replaced, notAsked: true, wantKept: true,
			old: func(seat *fleetdb.Seat) { seat.EndPending = true },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			values := paths.Values{
				Home: root, StateDB: filepath.Join(root, "pfm.db"), SIDDir: filepath.Join(root, "sid"),
				ProcRoot: filepath.Join(root, "proc"),
			}
			stat := filepath.Join(values.ProcRoot, "4242")
			if !tc.hostRuns {
				stat = values.ProcRoot
			}
			if err := os.MkdirAll(stat, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.hostRuns {
				body := "4242 (pfm) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 7 0 0\n"
				if err := os.WriteFile(filepath.Join(stat, "stat"), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			socket := newFakeHerdr(t).path
			old := fleetdb.Seat{
				SeatID: "old", SessionID: "chat-old", Engine: "cx", Backend: spawn.BackendHerdr, State: "live",
				HerdrSocket: socket, HerdrPane: "w1:p9", HerdrWorkspace: "w1", SeatHostPID: 4242, SeatHostStart: 7,
			}
			if tc.old != nil {
				tc.old(&old)
			}
			state := fleetdb.OpenSharedState(ctx, values)
			err := errors.Join(
				state.PutSeat(ctx, old),
				state.WriteSeatRun(old.SeatID, fleetdb.SeatRun{Binary: "codex"}),
			)
			if tc.second {
				other := old
				other.SeatID, other.SessionID, other.HerdrPane = "second", "chat-second", "w1:p8"
				err = errors.Join(err, state.PutSeat(ctx, other))
			}
			if err = errors.Join(err, state.Close()); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(chatrouter.SeatRecipe{
				Engine: pfmengine.Codex, Binary: "/bin/echo", Name: "w1", Terminal: spawn.BackendHerdr,
			})
			if err != nil {
				t.Fatal(err)
			}
			previous := LaunchExec
			LaunchExec = func(string, []string, []string) error { return nil }
			t.Cleanup(func() { LaunchExec = previous })
			var asked []string
			fakeSeatCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				asked = append(asked, call.Tool+" "+call.Args)
				return tc.answer
			})
			var stderr bytes.Buffer
			code := seatEngineWith([]string{"--yolo"}, &stderr, config.Runtime{Paths: values},
				&paths.MapEnv{Values: map[string]string{
					chatrouter.EnvSeatRecipe: string(raw), paths.EnvCrosschatChat: "chat-new", "HERDR_ENV": "1",
					"HERDR_PANE_ID": "w1:p1", "HERDR_WORKSPACE_ID": "w1", "HERDR_SOCKET_PATH": socket,
				}}, &adopted{}, &deps.FakeRunner{})
			state = fleetdb.OpenSharedState(ctx, values)
			_, kept, err := state.Seat(ctx, old.SeatID)
			if tc.second {
				_, second, secondErr := state.Seat(ctx, "second")
				if err = errors.Join(err, secondErr); !second {
					t.Errorf("the seat of a chat that ended another way was retired")
				}
			}
			if err = errors.Join(err, state.Close()); err != nil {
				t.Fatal(err)
			}
			wantAsked := []string{`ls {"all":true,"json":true,"killed":true,"uncapped":true}`}
			if tc.notAsked {
				wantAsked = nil
			}
			// The fake Herdr names no tab for the new pane: the reservation's own warning is not this test's.
			said := ""
			for _, line := range strings.SplitAfter(stderr.String(), "\n") {
				if !strings.Contains(line, "keeps its label") {
					said += line
				}
			}
			if code != 0 || kept != tc.wantKept || said != tc.wantStderr || !slices.Equal(asked, wantAsked) {
				t.Fatalf("seat-engine = %d, old seat kept=%t, stderr %q, asked %q; want 0, %t, %q, %q",
					code, kept, said, asked, tc.wantKept, tc.wantStderr, wantAsked)
			}
		})
	}
}
