package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestReloadMapsPfmsValuesToCrosschats(t *testing.T) {
	me := func(engine string) FakeAnswer {
		terminal := "tmux:/t/cc-1:%1"
		if engine == "omp" {
			terminal = "" // one on a screen reloads itself: TestReloadOfAnOMPChatOnAScreenAsksItsOMP
		}
		return FakeAnswer{JSON: map[string]any{"chat_id": "c1", "engine": engine, "terminal": terminal}}
	}
	rows := FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"chat_id": "c1", "engine": "claude", "terminal": "tmux:/t/cc-1:%1"},
		map[string]any{"chat_id": "c2", "engine": "claude", "terminal": "tmux:/t/cc-2:%1"},
		map[string]any{"chat_id": "c3", "engine": "claude", "terminal": "tmux:/t/cc-2:%2"},
		map[string]any{"chat_id": "c4", "engine": "claude", "terminal": ""},
	}}}
	done := FakeAnswer{Text: "reloading"}
	const (
		whoami = `whoami {"json":true}`
		list   = `ls {"json":true}`
	)
	runtime := &pfmconfig.Runtime{
		Config: pfmconfig.Config{Accounts: []pfmconfig.Account{{ID: 2, ConfigDir: "/cc/2"}}},
		Paths:  paths.Values{Home: t.TempDir(), StateDB: filepath.Join(t.TempDir(), "pfm.db")},
	}
	for _, test := range []struct {
		name      string
		reload    ReloadRequest
		answers   []FakeAnswer
		wantErr   string
		wantUsage bool
		wantAsked []string
	}{
		{
			name: "nothing given keeps everything", answers: []FakeAnswer{me("claude"), done},
			wantAsked: []string{whoami, `reload {"chat":"c1"}`},
		},
		{
			name: "every value", answers: []FakeAnswer{me("claude"), done},
			reload: ReloadRequest{
				Cache: "5m", Model: "opus", Effort: "HIGH", Then: []string{"a", "b"},
				New: true, Hide: true, Force: true,
			},
			wantAsked: []string{whoami, `reload {"chat":"c1","effort":"high","env":["CACHE_LIVE_CONTROL_MAIN_TTL=5m"],` +
				`"force":true,"hide":true,"model":"opus","new":true,"then":["a","b"]}`},
		},
		{
			name: "a cache word means nothing to Codex", answers: []FakeAnswer{me("codex"), done},
			reload: ReloadRequest{Cache: "1h", Effort: "ultra"}, wantAsked: []string{whoami, `reload {"chat":"c1","effort":"ultra"}`},
		},
		{
			name: "omp's short cache", answers: []FakeAnswer{me("omp"), done}, reload: ReloadRequest{Cache: "5m"},
			wantAsked: []string{whoami, `reload {"chat":"c1","env":["PI_CACHE_RETENTION=short"]}`},
		},
		{
			name: "omp's long cache", answers: []FakeAnswer{me("omp"), done}, reload: ReloadRequest{Cache: "1h"},
			wantAsked: []string{whoami, `reload {"chat":"c1","env":["PI_CACHE_RETENTION=long"]}`},
		},
		{
			name: "omp's level", answers: []FakeAnswer{me("omp"), done},
			reload:    ReloadRequest{Model: "lab/large", Effort: "XHigh"},
			wantAsked: []string{whoami, `reload {"chat":"c1","effort":"xhigh","model":"lab/large"}`},
		},
		{
			name: "a level omp has not", answers: []FakeAnswer{me("omp")}, reload: ReloadRequest{Effort: "ultra"},
			wantErr:   `unknown omp effort "ultra" (want off, minimal, low, medium, high, xhigh, max, persistent, auto)`,
			wantUsage: true, wantAsked: []string{whoami},
		},
		{
			name: "an account outside the roster", answers: []FakeAnswer{me("claude")}, reload: ReloadRequest{Account: 3},
			wantErr: "requested Claude account 3 is not in the configured roster", wantUsage: true, wantAsked: []string{whoami},
		},
		{
			name: "an effort Claude has not", answers: []FakeAnswer{me("claude")}, reload: ReloadRequest{Effort: "ultra"},
			wantErr:   `unknown Claude effort "ultra" (want low, medium, high, xhigh or max)`,
			wantUsage: true, wantAsked: []string{whoami},
		},
		{
			name: "outside a chat", wantAsked: []string{whoami},
			answers: []FakeAnswer{{Exit: 2, Text: "crosschat: this process runs inside no chat", Failed: true}},
			wantErr: "couldn't identify this chat: this process runs inside no chat",
		},
		{
			name: "by its server", reload: ReloadRequest{Socket: "/t/cc-1"}, answers: []FakeAnswer{rows, done},
			wantAsked: []string{list, `reload {"chat":"c1"}`},
		},
		{
			name: "by its pane", reload: ReloadRequest{Socket: "/t/cc-2", Pane: "%2"}, answers: []FakeAnswer{rows, done},
			wantAsked: []string{list, `reload {"chat":"c3"}`},
		},
		{
			name: "a server of two chats", reload: ReloadRequest{Socket: "/t/cc-2"}, answers: []FakeAnswer{rows},
			wantErr: "/t/cc-2 has multiple chats — run reload inside the chat instead", wantAsked: []string{list},
		},
		{
			name: "a server of none", reload: ReloadRequest{Socket: "/t/cc", Pane: "%1"}, answers: []FakeAnswer{rows},
			wantErr: "no live chat on /t/cc %1", wantAsked: []string{list},
		},
		{
			name: "refused", answers: []FakeAnswer{me("claude"), {Exit: 1, Text: "crosschat: reload: no", Failed: true}},
			wantErr: "reload: no", wantAsked: []string{whoami, `reload {"chat":"c1"}`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, fake := over(t, runtime, test.answers...)
			receipt, err := verbs.Reload(context.Background(), test.reload)
			wantReceipt := ""
			if test.wantErr == "" {
				wantReceipt = "reload scheduled in place (reloading)"
			}
			usage := errors.As(err, new(UsageError))
			if receipt != wantReceipt || errText(err) != test.wantErr || usage != test.wantUsage ||
				!reflect.DeepEqual(asked(t, fake), test.wantAsked) {
				t.Fatalf(
					"Reload = %q, %q (usage %v), asked %q\nwant %q, %q (usage %v), asked %q",
					receipt,
					errText(err),
					usage,
					asked(t, fake),
					wantReceipt,
					test.wantErr,
					test.wantUsage,
					test.wantAsked,
				)
			}
		})
	}
}

func TestReloadOntoAnAccountCarriesItsLaunchLine(t *testing.T) {
	for _, test := range []struct {
		name   string
		reload ReloadRequest
		want   string
		cache  string
	}{
		{name: "the chat keeps its model and effort", reload: ReloadRequest{Account: 2}, want: `"home":"{home}/.cc/2"`},
		{
			name: "what was asked wins",
			reload: ReloadRequest{
				Account: 2, Cache: "5m", Model: "opus", Effort: "low", Then: []string{"go"}, New: true, Force: true,
			},
			want:  `"effort":"low","force":true,"home":"{home}/.cc/2","model":"opus","new":true,"then":["go"]`,
			cache: "5m",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t, FakeAnswer{}, FakeAnswer{Text: "reloading"})
			rig.fake.Answer = func(call FakeCall) FakeAnswer {
				if call.Tool == "whoami" {
					return FakeAnswer{JSON: map[string]any{
						"chat_id": "c1", "session_id": "s1", "engine": "claude", "name": "w1",
						"directory": rig.dir, "terminal": "tmux:/t/cc-1:%1",
					}}
				}
				return FakeAnswer{Text: "reloading"}
			}
			if _, err := rig.verbs.Reload(context.Background(), test.reload); err != nil {
				t.Fatal(err)
			}
			want := []string{`whoami {"json":true}`, `reload {"chat":"c1",` + test.want + `} +launch`}
			if got := rig.told(t); !reflect.DeepEqual(got, want) {
				t.Fatalf("told %q\nwant %q", got, want)
			}
			env := rig.fake.Calls()[1].Args
			if test.cache != "" && !strings.Contains(env, `"CACHE_LIVE_CONTROL_MAIN_TTL=`+test.cache+`"`) {
				t.Fatalf("the launch carries no %s cache: %s", test.cache, env)
			}
		})
	}
}

// An omp chat without a screen, reloaded onto an account, keeps the cache it was last started with, and one never
// given a choice gets none.
func TestReloadOfAnOMPChatKeepsItsCacheChoice(t *testing.T) {
	for _, test := range []struct {
		name   string
		launch fleetdb.Launch
		cache  string // asked for
		want   string
	}{
		{name: "1h", launch: fleetdb.Launch{Cache1H: true}, want: "PI_CACHE_RETENTION=long"},
		{name: "5m", launch: fleetdb.Launch{Cache5M: true}, want: "PI_CACHE_RETENTION=short"},
		{name: "none", launch: fleetdb.Launch{}},
		{name: "asked over it", launch: fleetdb.Launch{Cache5M: true}, cache: "1h", want: "PI_CACHE_RETENTION=long"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t)
			rig.fake.Answer = func(call FakeCall) FakeAnswer {
				if call.Tool == "whoami" {
					return FakeAnswer{JSON: map[string]any{
						"chat_id": "c1", "session_id": "s1", "engine": "omp", "name": "w1",
						"directory": rig.dir, "terminal": "",
					}}
				}
				return FakeAnswer{Text: "reloading"}
			}
			test.launch.SessionID, test.launch.Engine, test.launch.Account = "s1", pfmengine.OMP, 1
			ctx := context.Background()
			if err := fleetdb.RecordLaunch(ctx, rig.verbs.Runtime.Paths, test.launch, 1); err != nil {
				t.Fatal(err)
			}
			if _, err := rig.verbs.Reload(ctx, ReloadRequest{Account: 1, Cache: test.cache}); err != nil {
				t.Fatal(err)
			}
			var asked struct {
				Env []string `json:"env"`
			}
			if err := json.Unmarshal([]byte(rig.fake.Calls()[1].Args), &asked); err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, entry := range asked.Env {
				if strings.HasPrefix(entry, "PI_CACHE_RETENTION=") {
					got += entry
				}
			}
			if got != test.want {
				t.Errorf("the reload hands crosschat %q, want %q", got, test.want)
			}
		})
	}
}

// A --new reload moves pfm's stored schedules to the chat first, so crosschat carries them on to the
// new one; a plain reload moves none.
func TestReloadNewMovesStoredSchedulesFirst(t *testing.T) {
	soon := time.Now().Add(48 * time.Hour).Truncate(time.Second)
	row := fleetdb.Schedule{
		SessionID: "s-1", Engine: "claude", Prompt: "tick", Interval: time.Hour, NextFire: soon, Created: time.Now(),
	}
	me := FakeAnswer{JSON: map[string]any{"chat_id": "c1", "engine": "claude"}}
	done := FakeAnswer{Text: "reloading"}
	const whoami = `whoami {"json":true}`
	for _, test := range []struct {
		name    string
		reload  ReloadRequest
		answers []FakeAnswer
		asked   []string
		left    int
	}{
		{
			name: "new", reload: ReloadRequest{New: true},
			answers: []FakeAnswer{me, {JSON: []any{}}, resolvedAs("idle", ""), {}, done},
			asked: []string{
				whoami, `schedule {"args":["ls"],"json":true}`, `resolve {"args":["s-1"]}`,
				`schedule {"args":["set"],"at":"` + soon.Format(time.RFC3339) +
					`","chat":"s-1","every":"1h0m0s","json":true,"prompt":"tick","wake":true}`,
				`reload {"chat":"c1","new":true}`,
			},
		},
		{name: "plain", answers: []FakeAnswer{me, done}, asked: []string{whoami, `reload {"chat":"c1"}`}, left: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			runtime := acting(t)
			state := fleetdb.OpenSharedState(ctx, runtime.Paths)
			defer func() {
				if err := state.Close(); err != nil {
					t.Error(err)
				}
			}()
			if _, err := state.CreateSchedule(ctx, row); err != nil {
				t.Fatal(err)
			}
			verbs, fake := over(t, runtime, test.answers...)
			if _, err := verbs.Reload(ctx, test.reload); err != nil {
				t.Fatal(err)
			}
			if asked := asked(t, fake); !reflect.DeepEqual(asked, test.asked) {
				t.Errorf("asked %q, want %q", asked, test.asked)
			}
			if rows, err := state.Schedules(ctx); err != nil || len(rows) != test.left {
				t.Errorf("rows %+v (%v), want %d", rows, err, test.left)
			}
		})
	}
}
