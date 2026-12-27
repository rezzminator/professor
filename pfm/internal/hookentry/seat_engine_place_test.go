package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// In Herdr the pane becomes a native seat hosting the engine, in place of the conversation's last one; a seat
// a restored open rebound to this very pane keeps its identity. A plain reload starts the chat in a new pane
// and closes the old one, whose hung-up host keeps its seat: the new start retires it, one seat remaining.
func TestSeatEngineInHerdrBecomesTheSeatHost(t *testing.T) {
	for _, test := range []struct{ name, rebound, reloaded string }{
		{name: "first start"},
		{name: "rebound by a restored open", rebound: "restored-seat"},
		{name: "reloaded into a new pane", reloaded: "old-seat"},
	} {
		t.Run(test.name, func(t *testing.T) { seatEngineInHerdr(t, test.rebound, test.reloaded) })
	}
}

func seatEngineInHerdr(t *testing.T, rebound, reloaded string) {
	root := t.TempDir()
	values := paths.Values{Home: root, StateDB: filepath.Join(root, "pfm.db"), SIDDir: filepath.Join(root, "sid")}
	engine, binary, want := pfmengine.Codex, "/bin/echo", "/bin/echo"
	if rebound != "" {
		engine, binary = pfmengine.Claude, "claude"
		want = filepath.Join(root, ".local", "share", "claude", "versions", "2.1.270")
		if err := errors.Join(os.MkdirAll(filepath.Dir(want), 0o700),
			testjail.WriteExecutableNeverRun(want, []byte("#!/bin/sh\nexit 0\n"), 0o700)); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(chatrouter.SeatRecipe{
		Engine: engine, Binary: binary, Name: "w1", Terminal: spawn.BackendHerdr,
	})
	if err != nil {
		t.Fatal(err)
	}
	socket := newFakeHerdr(t).path
	var ran []string
	previous := LaunchExec
	LaunchExec = func(_ string, argv, _ []string) error {
		ran = argv
		return nil
	}
	t.Cleanup(func() { LaunchExec = previous })
	if rebound != "" {
		state := fleetdb.OpenSharedState(context.Background(), values)
		err := state.PutSeat(context.Background(), fleetdb.Seat{
			SeatID:         rebound,
			SessionID:      "chat-1",
			Engine:         string(engine),
			Name:           "w1",
			Backend:        spawn.BackendHerdr,
			HerdrSocket:    socket,
			HerdrPane:      "w1:p1",
			HerdrWorkspace: "w1",
			State:          "lost",
		})
		if err = errors.Join(err, state.Close()); err != nil {
			t.Fatal(err)
		}
	}
	if reloaded != "" {
		state := fleetdb.OpenSharedState(context.Background(), values)
		err := state.PutSeat(context.Background(), fleetdb.Seat{
			SeatID: reloaded, SessionID: "chat-1", Engine: string(engine), Name: "w1", Backend: spawn.BackendHerdr,
			HerdrSocket: socket, HerdrPane: "w1:p9", HerdrWorkspace: "w1", State: "live", SeatHostPID: 4242,
		})
		if err = errors.Join(err, state.Close()); err != nil {
			t.Fatal(err)
		}
	}
	var stderr bytes.Buffer
	code := seatEngineWith(
		[]string{"--yolo"},
		&stderr,
		config.Runtime{Paths: values},
		&paths.MapEnv{Values: map[string]string{
			chatrouter.EnvSeatRecipe: string(raw), paths.EnvCrosschatChat: "chat-1", "HERDR_ENV": "1",
			"HERDR_PANE_ID": "w1:p1", "HERDR_WORKSPACE_ID": "w1", "HERDR_SOCKET_PATH": socket,
		}},
		&adopted{},
		&deps.FakeRunner{},
	)
	state := fleetdb.OpenSharedState(context.Background(), values)
	seat, found, err := state.SeatBySession(context.Background(), "chat-1")
	run, runErr := state.ReadSeatRun(seat.SeatID)
	seats, seatsErr := state.Seats(context.Background())
	if err = errors.Join(err, runErr, seatsErr, state.Close()); err != nil || !found {
		t.Fatalf("no seat of the chat: %v; seat-engine = %d %q", err, code, stderr.String())
	}
	if code != 0 || len(ran) != 4 || !slices.Equal(ran[1:], []string{"internal", "seat-host", seat.SeatID}) ||
		seat.HerdrPane != "w1:p1" || (rebound != "" && seat.SeatID != rebound) || seat.Engine != string(engine) || seat.Name != "w1" ||
		run.Binary != want || len(seats) != 1 || seat.SeatID == "old-seat" {
		t.Fatalf(
			"seat-engine = %d %q, started %q on seat %+v running %q, %d seats; want the one host of w1 in w1:p1 running %q",
			code,
			stderr.String(),
			ran,
			seat,
			run.Binary,
			len(seats),
			want,
		)
	}
}
