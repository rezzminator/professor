package hookentry

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Codex picks its session id at its start: the launch pfm kept by the chat's id moves to it. The record of an
// engine started inside another engine's chat stays that chat's.
func TestHerdrStateStartMovesTheLaunchToTheSession(t *testing.T) {
	for _, test := range []struct {
		name     string
		recorded pfmengine.ID
		want     map[string]int // the accounts by session
	}{
		{name: "its own engine", recorded: pfmengine.Codex, want: map[string]int{"s1": 7}},
		{name: "another engine's chat", recorded: pfmengine.Claude, want: map[string]int{"chat-1": 7}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			values := paths.Values{Home: root, StateDB: filepath.Join(root, "pfm.db")}
			ctx := context.Background()
			if err := fleetdb.RecordLaunch(ctx, values, fleetdb.Launch{
				SessionID: "chat-1", Engine: test.recorded, Account: 7,
			}, 1); err != nil {
				t.Fatal(err)
			}
			jail, now := newHerdrJail(t), int64(0)
			env := herdrPaneEnv(newFakeHerdr(t), "w1:p1")
			env[paths.EnvCrosschatChat] = "chat-1"
			hook := jail.deps(env, &now)
			hook.seatPaths = &values
			var stderr bytes.Buffer
			if code := reportToHerdr([]string{"--engine", "codex", "start"}, strings.NewReader(`{"session_id":"s1"}`),
				&stderr, hook); code != 0 {
				t.Fatalf("start = %d %q", code, stderr.String())
			}
			launches, err := fleetdb.OpenLaunches(ctx, values)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{}
			for _, session := range []string{"s1", "chat-1"} {
				launch, err := launches.LaunchFor(ctx, session)
				if err == nil {
					got[session] = launch.Account
				} else if !errors.Is(err, fleetdb.ErrNoLaunch) {
					t.Fatal(err)
				}
			}
			if err := launches.Close(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("launch accounts %v, want %v (stderr %q)", got, test.want, stderr.String())
			}
		})
	}
}
