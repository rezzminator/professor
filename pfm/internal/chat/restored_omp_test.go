package chat

import (
	"bytes"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const ompMovedTo = "019f0000-0000-7000-8000-00000000000b"

// The line Herdr types for a restored omp pane opens the chat once: through its seat when pfm holds a dead one,
// by omp itself when it holds none, and not at all while the seat's omp runs.
func TestResumeRestoredOMPOpensTheChatOnce(t *testing.T) {
	for _, test := range []struct {
		name, state, stderr string
		alive, handled      bool
		starts              []string
	}{
		{name: "a chat of no seat"},
		{
			name: "a dead seat", state: "live", handled: true, starts: []string{ompChat},
			stderr: "pfm chat open: no account\n",
		},
		{
			name: "a live seat", state: "live", alive: true, handled: true,
			stderr: "pfm internal herdr-shell resume-omp: chat " + ompChat +
				" not resumed: it runs in Herdr pane w6:p3; pfm chat open INTEGRATION shows it\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok {
					return value, code
				}
				return nil, "unexpected_method"
			})
			runtime, db, seat := nativeChatSeat(t, socket, "lost")
			runtime.Config = config.Config{}
			seat.Engine, seat.SessionID, seat.State = string(pfmengine.OMP), ompChat, test.state
			if test.state == "" {
				if err := db.DeleteSeat(t.Context(), seat.SeatID); err != nil {
					t.Fatal(err)
				}
			} else {
				nativeChatHost(t, db, seat, test.alive)
			}
			var starts []string
			var stdout, stderr bytes.Buffer
			handled, code := ResumeRestoredOMP(t.Context(), ompChat,
				restoredStart(&starts, errors.New("no account")), &stdout, &stderr, runtime)
			if handled != test.handled || (code != 0) != test.handled || stderr.String() != test.stderr ||
				!slices.Equal(starts, test.starts) {
				t.Errorf("handled %t, code %d, started %q, said %q; want %t, %q, %q",
					handled, code, starts, stderr.String(), test.handled, test.starts, test.stderr)
			}
		})
	}
}

// A seat whose omp moved to another chat and died unrecorded follows it when Herdr says its pane ran that chat,
// and only then.
func TestARestoredOMPSeatFollowsTheChatHerdrNames(t *testing.T) {
	for _, test := range []struct {
		name, named string
		alive       bool
		want        string
	}{
		{name: "Herdr names the chat typed", named: ompMovedTo, want: ompMovedTo},
		{name: "Herdr names another", named: "019f0000-0000-7000-8000-00000000000c", want: ompChat},
		{name: "Herdr names none", want: ompChat},
		{name: "its omp runs", named: ompMovedTo, alive: true, want: ompChat},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(testjail.Fleet(t), "agent")
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				value, code, ok := nativeChatProof(req, "w6:p3")
				if !ok {
					return nil, "unexpected_method"
				}
				if req.Method == "pane.get" && test.named != "" {
					value.(map[string]any)["pane"].(map[string]any)["agent_session"] = map[string]any{
						"source": "herdr:omp",
						"agent":  "omp",
						"kind":   "path",
						"value": filepath.Join(
							root,
							"sessions",
							"-fixture",
							"2030-01-02T03-04-05-006Z_"+test.named+".jsonl",
						),
					}
				}
				return value, code
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			runtime.Paths.Roots = map[pfmengine.ID][]string{pfmengine.OMP: {root}}
			seat.Engine, seat.SessionID = string(pfmengine.OMP), ompChat
			nativeChatHost(t, db, seat, test.alive)
			t.Setenv("HERDR_SOCKET_PATH", socket)
			t.Setenv("HERDR_PANE_ID", "w6:p3")
			if err := followRestoredOMP(t.Context(), runtime, ompMovedTo); err != nil {
				t.Fatal(err)
			}
			stored, _, err := db.Seat(t.Context(), seat.SeatID)
			if err != nil || stored.SessionID != test.want {
				t.Errorf("the seat holds %s, %v; want %s", stored.SessionID, err, test.want)
			}
		})
	}
}
