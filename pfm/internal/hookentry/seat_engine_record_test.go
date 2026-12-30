package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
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

// An omp chat runs on, and is recorded with, the cache crosschat was given for it, by its launch or by a reload
// since: never the one of the omp chat whose tool shell it was started from.
func TestSeatEngineRunsAndRecordsAnOMPChatsCache(t *testing.T) {
	const session = "019f0000-0000-7000-8000-00000000000a"
	for _, test := range []struct {
		name, given, value string // what crosschat was given, and the variable's value in the chat's terminal
		named              bool   // the recipe names the variable
		want               fleetdb.Launch
		runs               string
	}{
		{name: "chosen at its launch", given: "PI_CACHE_RETENTION", value: "long", named: true, want: fleetdb.Launch{Cache1H: true}, runs: "long"},
		{name: "by a reload since", given: "PI_CACHE_RETENTION", value: "short", want: fleetdb.Launch{Cache5M: true}, runs: "short"},
		{name: "of the chat it was started from", value: "short"},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			agent := filepath.Join(t.TempDir(), "agent")
			recipe := chatrouter.SeatRecipe{
				Engine: pfmengine.OMP, Binary: "omp", Name: "w1", Terminal: spawn.BackendTmux,
				Env: []string{"PI_CODING_AGENT_DIR"},
			}
			if test.named {
				recipe.Env = append(recipe.Env, "PI_CACHE_RETENTION")
			}
			raw, err := json.Marshal(recipe)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("OMPCODE", "1")
			t.Setenv("PI_CACHE_RETENTION", test.value)
			host := &deps.FakeRunner{}
			host.ScriptLookPath("omp", "/opt/omp", nil)
			var environ []string
			previous := LaunchExec
			LaunchExec = func(_ string, _, env []string) error { environ = env; return nil }
			t.Cleanup(func() { LaunchExec = previous })
			var stderr bytes.Buffer
			code := seatEngineWith([]string{"--resume", session}, &stderr, config.Runtime{
				Paths:  values,
				Config: config.Config{OMPAccounts: []config.OMPAccount{{ID: 1, Home: agent}}},
			}, &paths.MapEnv{Values: map[string]string{
				chatrouter.EnvSeatRecipe: string(raw), paths.EnvCrosschatChat: "chat-1", "CROSSCHAT_ENV": test.given,
				"TMUX": filepath.Join(values.TmuxDir, "om-1-2-3") + ",1,0", "TMUX_PANE": "%0",
				"PI_CODING_AGENT_DIR": agent, "PI_CACHE_RETENTION": test.value,
			}}, &adopted{}, host)
			if code != 0 || stderr.String() != "" {
				t.Fatalf("seat-engine = %d %q", code, stderr.String())
			}
			runs := ""
			for _, entry := range environ {
				if value, found := strings.CutPrefix(entry, "PI_CACHE_RETENTION="); found {
					runs += value
				}
			}
			launches, err := fleetdb.OpenLaunches(context.Background(), values)
			if err != nil {
				t.Fatal(err)
			}
			launch, err := launches.LaunchFor(context.Background(), session)
			if err = errors.Join(err, launches.Close()); err != nil {
				t.Fatal(err)
			}
			if runs != test.runs || launch.Cache1H != test.want.Cache1H || launch.Cache5M != test.want.Cache5M ||
				launch.Account != 1 {
				t.Errorf("omp runs on cache %q, recorded %+v; want %q, %+v", runs, launch, test.runs, test.want)
			}
		})
	}
}
