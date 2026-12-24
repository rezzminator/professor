package call

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A window the user opened by typing opencode has no seat: its title proves the
// chat it shows, at the call and again when a then steer follows the turn, and
// a window that moved on to another chat is typed into by neither.
func TestHandStartedOpenCodeWindowTakesACallAndItsThenSteer(t *testing.T) {
	for _, tc := range []struct{ name, title, refusal, movedTo string }{
		{name: "shows the chat", title: "OC | LABBER"},
		{name: "moves on before the steer", title: "OC | LABBER", movedTo: "OC | LAB"},
		{
			name: "shows another", title: "OC | LAB",
			refusal: "herdr pane w1:p2 ownership unproved: no durable owner\n" +
				`prove OpenCode window w1:p2: it shows "OC | LAB", not "LABBER"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload, typed := "", 0
			socket := newNativeSocket(t, func(request nativeRequest) (any, string) {
				switch request.Method {
				case "pane.read":
					return nativePaneRead(request, payload+"\n"+openCodeTestScreen("")), ""
				case "pane.send_input":
					payload += "\n" + request.Params["text"].(string)
					typed++
				}
				return map[string]any{"type": "ok"}, ""
			})
			socket.show(tc.title)
			target := Target{
				Backend:    "herdr",
				SocketPath: socket.path,
				Pane:       "w1:p2",
				Engine:     string(pfmengine.OpenCode),
				Name:       "LABBER",
			}
			engine := nativeEngine(t, Target{})
			t.Setenv(paths.EnvStateDB, filepath.Join(t.TempDir(), "state.db"))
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
				t.Fatalf(
					"call = %+v typed %d spawns %d, want delivered, one steer armed",
					result,
					typed,
					len(spawner.spawned()),
				)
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
				if result.Code != CodeUndelivered || typed != 1 {
					t.Fatalf("then steer = %+v err=%v typed %d, want nothing typed", result, err, typed)
				}
				return
			}
			if err != nil || result.Code != 0 || typed != 2 {
				t.Fatalf("then steer = %+v err=%v typed %d, want it delivered", result, err, typed)
			}
		})
	}
}
