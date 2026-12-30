package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
)

// The arguments crosschat starts omp by name the chat's own session, never the one a fork came from, and tell a
// turn with no terminal by their first word.
func TestSessionOfOMPArgs(t *testing.T) {
	const own, other = "019f0000-0000-7000-8000-00000000000a", "019f0000-0000-7000-8000-00000000000b"
	for _, test := range []struct {
		args    []string
		session string
		turn    bool
	}{
		{args: []string{"--session-id", own, "-e", "/x/omp.js"}, session: own},
		{args: []string{"--resume=" + own}, session: own},
		{args: []string{"--fork", other, "--session-id", own}, session: own},
		{args: []string{"-p", "--mode", "json", "--resume", own, "--", "hi"}, session: own, turn: true},
		{args: []string{"--", "--resume", other}},
	} {
		if got := sessionOfArgs(pfmengine.OMP, test.args); got != test.session {
			t.Errorf("session of %q = %q, want %q", test.args, got, test.session)
		}
		if got := headlessTurn(pfmengine.OMP, test.args); got != test.turn {
			t.Errorf("%q is a turn: %v, want %v", test.args, got, test.turn)
		}
	}
}

// A restored omp chat starts with the restrictions it was lost with, though crosschat's line for it has none; one
// that cannot be carried refuses the start.
func TestSeatEngineRestoresAnOMPChatWithItsRestrictions(t *testing.T) {
	const session = "019f0000-0000-7000-8000-00000000000a"
	asked := []string{"--resume", session, "-e", "/x/omp.js"}
	for _, test := range []struct {
		name, refusal string
		saved, want   []string
	}{
		{
			name: "carried", saved: []string{"--session-id", session, "--approval-mode", "always-ask", "--no-pty"},
			want: append(slices.Clone(asked), "--approval-mode", "always-ask", "--no-pty"),
		},
		{
			name: "without its value", saved: []string{"--session-id", session, "--approval-mode"},
			want: []string{"--session-id", session, "--approval-mode"},
			refusal: seatEngineVerb + ": the chat would come back with more permission than it had: " +
				"the saved launch restricts the chat by --approval-mode without its value\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			values := paths.Values{
				Home:    root,
				StateDB: filepath.Join(root, "pfm.db"),
				SIDDir:  filepath.Join(root, "sid"),
			}
			socket := newFakeHerdr(t).path
			previous := LaunchExec
			LaunchExec = func(string, []string, []string) error { return nil }
			t.Cleanup(func() { LaunchExec = previous })
			raw, err := json.Marshal(chatrouter.SeatRecipe{
				Engine: pfmengine.OMP, Binary: "/bin/echo", Name: "w1", Terminal: spawn.BackendHerdr,
			})
			if err != nil {
				t.Fatal(err)
			}
			state := fleetdb.OpenSharedState(ctx, values)
			if err := errors.Join(state.PutSeat(ctx, fleetdb.Seat{
				SeatID:         "restored-seat",
				SessionID:      session,
				Engine:         string(pfmengine.OMP),
				Name:           "w1",
				Backend:        spawn.BackendHerdr,
				HerdrSocket:    socket,
				HerdrPane:      "w1:p1",
				HerdrWorkspace: "w1",
				State:          "lost",
			}), state.WriteSeatRun("restored-seat", fleetdb.SeatRun{Binary: "/bin/echo", Args: test.saved, CWD: root}),
				state.Close()); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			code := seatEngineWith(
				asked,
				&stderr,
				config.Runtime{Paths: values},
				&paths.MapEnv{Values: map[string]string{
					chatrouter.EnvSeatRecipe: string(raw), paths.EnvCrosschatChat: "chat-1", "HERDR_ENV": "1",
					"HERDR_PANE_ID": "w1:p1", "HERDR_WORKSPACE_ID": "w1", "HERDR_SOCKET_PATH": socket,
				}},
				&adopted{},
				&deps.FakeRunner{},
			)
			state = fleetdb.OpenSharedState(ctx, values)
			run, err := state.ReadSeatRun("restored-seat")
			if err = errors.Join(err, state.Close()); err != nil {
				t.Fatal(err)
			}
			if (code != 0) != (test.refusal != "") || stderr.String() != test.refusal ||
				!slices.Equal(run.Args, test.want) {
				t.Errorf("seat-engine = %d %q, running %q; want %q running %q", code, stderr.String(), run.Args,
					test.refusal, test.want)
			}
		})
	}
}
