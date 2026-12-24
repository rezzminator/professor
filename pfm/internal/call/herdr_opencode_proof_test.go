package call

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An OpenCode window is typed into, by a call and by the then steer that follows
// its turn, only while it is proved to show the chat meant: by a title one chat
// bears, else by the texts on its screen, and never on a guess.
func TestOpenCodeWindowTakesOnlyItsOwnChatsMessages(t *testing.T) {
	const (
		unnamed = "New session - 2026-01-02T03:04:05.678Z"
		guess   = `" may be live in Herdr pane w1:p2, but that window reads "`
		rename  = ", and its screen does not tell them apart. " +
			"Give the chat its own name in that window (/rename), then use that name"
		shows = "prove OpenCode window w1:p2: it shows "
	)
	for _, tc := range []struct {
		name, title, above, id, chat string
		seat                         bool   // pfm launched the window, for the chat id
		refusal                      string // of the call, typing nothing
		movedTo                      string // the title once the call landed
	}{
		{name: "named", title: "OC | LABBER", id: "ses_labber", chat: "LABBER"},
		{name: "moves on before the steer", title: "OC | LABBER", id: "ses_labber", chat: "LABBER", movedTo: "OC | LAB"},
		{
			name: "shows another", title: "OC | LAB", id: "ses_labber", chat: "LABBER",
			refusal: shows + `"LAB", not "LABBER"`,
		},
		{name: "on its sub-agent", title: "OC | Read the shelves", id: "ses_labber", chat: "LABBER"},
		{
			name: "a shared name, told by a prompt", title: "OC | TWIN", id: "ses_twin_b", chat: "TWIN",
			above: "\n  ┃  hello\n\n  ┃  count the pages\n  ┃  of volume b\n",
		},
		{
			name: "a shared name, told by an answer", title: "OC | TWIN", id: "ses_twin_a", chat: "TWIN",
			above: "  Volume a holds exactly forty pages, all\n  numbered.\n",
		},
		{
			name: "a shared name, the other's prompt", title: "OC | TWIN", id: "ses_twin_a", chat: "TWIN",
			above:   "\n  ┃  count the pages of volume b\n",
			refusal: shows + `"TWIN", not "TWIN"`,
		},
		{
			name: "a shared name, one prompt in both", title: "OC | TWIN", id: "ses_twin_a", chat: "TWIN",
			above: "\n  ┃  hello\n", refusal: `OpenCode chat "TWIN` + guess + `OC | TWIN", which fits 2 chats` + rename,
		},
		{
			name: "a shared name, rows of both", title: "OC | TWIN", id: "ses_twin_a", chat: "TWIN",
			above:   "\n  ┃  count the pages of volume a\n\n  ┃  count the pages of volume b\n",
			refusal: `OpenCode chat "TWIN` + guess + `OC | TWIN", which fits 2 chats` + rename,
		},
		{name: "unnamed", title: "OpenCode", id: "ses_new_b", chat: unnamed, above: "\n  ┃  sweep the attic\n"},
		{
			name: "unnamed, a prompt cut off at the top", title: "OpenCode", id: "ses_new_a", chat: unnamed,
			above: "  ┃  status?\n", refusal: `OpenCode chat "` + unnamed + guess + `OpenCode", which fits 3 chats` + rename,
		},
		{
			name: "the home screen", title: "OpenCode", id: "ses_new_a", chat: unnamed,
			refusal: shows + `"OpenCode", not "` + unnamed + `"`,
		},
		{name: "a seat's own chat", title: "OC | LABBER", id: "ses_labber", seat: true},
		{
			name: "a seat moved to another chat", title: "OC | LAB", id: "ses_labber", seat: true,
			refusal: shows + `"LAB", not "ses_labber"`,
		},
		{name: "a seat's chat before its first prompt", title: "OpenCode", id: "ses_silent", seat: true},
		{name: "a seat's chat no store holds", title: "OpenCode", id: "ses_elsewhere", seat: true},
		{
			name: "a seat of no known chat, its window showing one", title: "OC | LABBER", id: "ses_elsewhere", seat: true,
			refusal: shows + `"LABBER", not "ses_elsewhere"`,
		},
		{
			name: "a silent seat's window showing messages", title: "OpenCode", id: "ses_silent", seat: true,
			above:   "\n  ┃  hello\n",
			refusal: `OpenCode chat "ses_silent` + guess + `OpenCode", which fits 3 chats` + rename,
		},
		{
			name: "a seat that left its unnamed chat", title: "OpenCode", id: "ses_new_a", seat: true,
			refusal: shows + `"OpenCode", not "ses_new_a"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A paste stands in the box until Enter draws it as a prompt, which
			// the chat's store then holds.
			payload, pending, typed := "", "", 0
			var say func(session, role, text string)
			socket := newNativeSocket(t, func(request nativeRequest) (any, string) {
				if pane := request.Params["pane_id"]; pane != nil && pane != "w1:p2" {
					t.Errorf("another pane was touched: %+v", request)
				}
				switch request.Method {
				case "pane.read":
					return nativePaneRead(request, tc.above+payload+"\n"+openCodeTestScreen("")), ""
				case "pane.send_input":
					pending = request.Params["text"].(string)
					typed++
				case "pane.send_keys":
					if pending != "" {
						payload += "\n\n  ┃  " + strings.ReplaceAll(pending, "\n", "\n  ┃  ") + "\n"
						if tc.id != "ses_elsewhere" {
							say(tc.id, "user", pending)
						}
						pending = ""
					}
				}
				return map[string]any{"type": "ok"}, ""
			})
			socket.show(tc.title)
			target := Target{
				Backend: "herdr", SocketPath: socket.path, Pane: "w1:p2",
				Engine: string(pfmengine.OpenCode), Name: tc.chat, ID: tc.id,
			}
			engine := nativeEngine(t, Target{})
			if tc.seat {
				owner := target
				owner.Session = tc.id
				seedNativeOwner(t, owner)
			} else {
				t.Setenv(paths.EnvStateDB, filepath.Join(t.TempDir(), "state.db"))
			}
			say = seedOpenCodeChats(t)
			spawner := &fakeSpawner{}
			engine.spawner = spawner
			result, err := engine.CallTarget(
				context.Background(),
				target,
				Request{Message: "first", Then: []string{"second"}},
			)
			if err != nil {
				t.Fatal(err)
			}
			if tc.refusal != "" {
				want := "ABORT: Herdr ownership could not be proved; nothing was typed: " + tc.refusal
				if result.Code != CodeUndelivered || result.Message != want || typed != 0 {
					t.Fatalf("call = %+v typed %d, want refused with %q", result, typed, want)
				}
				return
			}
			if result.Code != 0 || result.Status != statusDelivered || typed != 1 || len(spawner.spawned()) != 1 {
				t.Fatalf("call = %+v typed %d spawns %d, want delivered, one steer armed",
					result, typed, len(spawner.spawned()))
			}
			turn := *spawner.spawned()[0].herdrTurn
			turn.SawWorking = true // the turn ran and ended before the steer's first read
			evidence, err := json.Marshal(turn)
			if err != nil {
				t.Fatal(err)
			}
			engine.env = &paths.MapEnv{Values: map[string]string{herdrTurnEnv: string(evidence)}}
			if tc.movedTo != "" {
				socket.show(tc.movedTo)
			}
			result, err = engine.DeliverThen(context.Background(), ThenWait{
				Backend:    "herdr",
				SocketPath: socket.path,
				Target:     "w1:p2",
				Engine:     target.Engine,
				Steers:     []string{"second"},
			})
			if tc.movedTo != "" {
				want := "ABORT: Herdr ownership could not be proved; nothing was typed: " + shows + `"LAB", not "ses_labber"`
				if result.Code != CodeUndelivered || result.Message != want || typed != 1 {
					t.Fatalf("then steer = %+v err=%v typed %d, want %q and nothing typed", result, err, typed, want)
				}
				return
			}
			if err != nil || result.Code != 0 || typed != 2 {
				t.Fatalf("then steer = %+v err=%v typed %d, want it delivered", result, err, typed)
			}
		})
	}
}
