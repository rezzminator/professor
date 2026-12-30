package picker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// The planners a reload onto an account renders with, as cmd/pfm registers them.
func init() {
	action.RegisterPlanner(pfmengine.Claude, claudeengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.OMP, ompengine.HeadlessPlanner{})
}

const liveID = "55555555-5555-4555-8555-555555555555"

// crosschatFake puts a crosschat answering by tool behind the picker's verbs, and returns its runtime and every
// call as `{tool} {args}`.
func crosschatFake(t *testing.T, answers map[string]chatrouter.FakeAnswer) (pfmconfig.Runtime, func() []string) {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "crosschat")
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvStateDB, filepath.Join(root, "pfm.db"))
	t.Setenv(paths.EnvCacheDB, filepath.Join(root, "cache.db"))
	fake := &chatrouter.FakeCrosschat{Answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		answer, scripted := answers[call.Tool]
		if !scripted {
			t.Errorf("crosschat was asked %s %s, which no answer is written for", call.Tool, call.Args)
			return chatrouter.FakeAnswer{Exit: 1, Text: "unscripted", Failed: true}
		}
		return answer
	}}
	host := &deps.FakeRunner{}
	host.ScriptLookPath("claude", "/opt/claude", nil)
	previous := newVerbs
	t.Cleanup(func() { newVerbs = previous })
	newVerbs = func(runtime *pfmconfig.Runtime, warnings io.Writer) chatrouter.Verbs {
		return chatrouter.Verbs{
			Verbs:   chat.Verbs{Runtime: runtime, Warnings: warnings},
			Env:     &paths.MapEnv{Values: map[string]string{chatrouter.EnvBin: bin}},
			Record:  func(context.Context, fleetdb.CommsEvent) error { return nil },
			Runner:  fake.Runner(bin, host),
			Session: func(context.Context, string) (string, error) { return "", nil },
		}
	}
	if listing, ok := answers["ls"]; ok && listing.JSON == nil {
		listing.JSON = map[string]any{"chats": []any{
			map[string]any{
				"chat_id":   "c1",
				"engine":    "claude",
				"directory": root,
				"terminal":  "tmux:" + filepath.Join(root, "tmux", "cc-1") + ":%0",
			},
		}}
		answers["ls"] = listing
	}
	config := pfmconfig.Defaults(root, []string{
		filepath.Join(root, "1", "projects"), filepath.Join(root, "2", "projects"),
	}, filepath.Join(root, "codex"))
	config.Claude.Binary = "claude"
	for _, account := range config.Accounts {
		if err := os.MkdirAll(account.ConfigDir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runtime := pfmconfig.Runtime{
		Paths: paths.Values{
			Home: root, TmuxDir: filepath.Join(root, "tmux"), SIDDir: filepath.Join(root, "sid"),
			StateDB: filepath.Join(root, "pfm.db"),
		},
		Config: config,
	}
	return runtime, func() []string {
		lines := []string{}
		for _, call := range fake.Calls() {
			lines = append(lines, call.Tool+" "+strings.ReplaceAll(launchCut(t, call.Args), root, "{root}"))
		}
		return lines
	}
}

// A background agent the menu took for a resumable chat, its process unseen when the menu was drawn, still opens as
// the agent it is.
func TestAPickedBackgroundAgentOpensAsTheAgentItIs(t *testing.T) {
	answers := map[string]chatrouter.FakeAnswer{}
	runtime, told := crosschatFake(t, answers)
	home := runtime.Config.Accounts[0].ConfigDir
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(home, "sessions", fmt.Sprintf("%d.json", os.Getpid())),
		fmt.Appendf(nil, `{"pid":%d,"sessionId":%q,"kind":"bg"}`, os.Getpid(), liveID), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	answers["status"] = chatrouter.FakeAnswer{JSON: map[string]any{
		"chat_id": "c1", "session_id": liveID, "name": "w1", "engine": "claude", "state": "idle",
		"home": home, "directory": runtime.Paths.Home,
	}}
	layer := newVerbs
	asked := ""
	newVerbs = func(runtime *pfmconfig.Runtime, warnings io.Writer) chatrouter.Verbs {
		verbs := layer(runtime, warnings)
		verbs.OpenAgent = func(
			_ context.Context, row compose.Row, account int, cache1H bool, _ io.Writer,
		) (string, string, error) {
			asked = fmt.Sprintf("%s %s account %d cache1h %t", row.Kind, row.ID, account, cache1H)
			return "agent line", "", nil
		}
		return verbs
	}
	var stdout, stderr strings.Builder
	code := openPickedRow(context.Background(), compose.Row{Kind: compose.ResumeClaude, ID: liveID},
		2, true, "", &stdout, &stderr, &runtime)
	if code != 0 || stdout.String() != "agent line\n" || stderr.String() != "" ||
		asked != "agent "+liveID+" account 2 cache1h true" ||
		!slices.Equal(told(), []string{`status {"args":["` + liveID + `"],"json":true}`}) {
		t.Fatalf("open = %d, stdout %q, stderr %q, agent opener asked %q, crosschat told %q",
			code, stdout.String(), stderr.String(), asked, told())
	}
}

func TestPickerRowsShowCrosschatLiveState(t *testing.T) {
	const busyID, waitingID, idleID = "s-busy", "s-waiting", "s-idle"
	chatRow := func(session, state string) map[string]any {
		return map[string]any{"chat_id": "c-" + session, "session_id": session, "state": state}
	}
	runtime, told := crosschatFake(t, map[string]chatrouter.FakeAnswer{
		"ls": {JSON: map[string]any{"chats": []any{
			chatRow(busyID, "busy"), chatRow(waitingID, "waiting"), chatRow(idleID, "idle"),
		}}},
		"schedule": {JSON: []any{
			map[string]any{"schedule_id": 1, "to": "w1", "last_at": "2030-01-01 10:00:00"},
			map[string]any{"schedule_id": 2, "to": "w2", "last_at": "-"},
		}},
		"resolve": {JSON: map[string]any{"chat_id": "c1", "session_id": idleID}},
	})
	verbsOnly := newVerbs(&runtime, io.Discard)
	reading, err := verbsOnly.Live(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows := overlayLive([]compose.Row{
		{Kind: compose.LiveClaude, ID: busyID},
		{Kind: compose.LiveClaude, ID: waitingID, Working: true},
		{Kind: compose.LiveCodex, ID: idleID, Working: true, Blocked: true},
		{Kind: compose.LiveClaude, ID: "s-unknown", Working: true},
		{Kind: compose.ResumeClaude, ID: busyID},
	}, reading)
	want := []compose.Row{
		{Kind: compose.LiveClaude, ID: busyID, Working: true},
		{Kind: compose.LiveClaude, ID: waitingID, Blocked: true},
		{Kind: compose.LiveCodex, ID: idleID, Blocked: true},
		{Kind: compose.LiveClaude, ID: "s-unknown", Working: true},
		{Kind: compose.ResumeClaude, ID: busyID},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows %+v\nwant %+v", rows, want)
	}
	if wantFired := map[string]bool{idleID: true}; !reflect.DeepEqual(reading.Fired, wantFired) {
		t.Errorf("fired %v, want %v", reading.Fired, wantFired)
	}
	wantTold := []string{
		`ls {"json":true}`,
		`schedule {"args":["ls"],"fired":true,"json":true}`,
		`resolve {"args":["w1"]}`,
	}
	if got := told(); !reflect.DeepEqual(got, wantTold) {
		t.Errorf("told %q, want %q", got, wantTold)
	}
}

// launchCut cuts a rendered launch line to " +launch", keeping of its environment the cache the person chose.
func launchCut(t *testing.T, args string) string {
	t.Helper()
	flags := map[string]any{}
	if err := json.Unmarshal([]byte(args), &flags); err != nil {
		t.Fatalf("crosschat was told %q: %v", args, err)
	}
	if _, launched := flags["args"].([]any); !launched || flags["env"] == nil {
		return args
	}
	env, _ := flags["env"].([]any)
	flags["env"] = slices.DeleteFunc(env, func(entry any) bool {
		return !strings.HasPrefix(fmt.Sprint(entry), "CACHE_LIVE_CONTROL_MAIN_TTL=") &&
			!strings.HasPrefix(fmt.Sprint(entry), action.EnvOMPCache+"=")
	})
	delete(flags, "args")
	cut, err := json.Marshal(flags)
	if err != nil {
		t.Fatal(err)
	}
	return string(cut) + " +launch"
}

// The cache chosen for an omp chat in the picker reaches crosschat, for a new chat and a stored one.
func TestAPickedOMPChatCarriesItsCache(t *testing.T) {
	for _, test := range []struct {
		kind    compose.Kind
		cache1H bool
		verb    string // crosschat's, which starts the chat
		want    []string
	}{
		{compose.NewOMP, true, "new", []string{"PI_CACHE_RETENTION=long"}},
		{compose.NewOMP, false, "new", []string{"PI_CACHE_RETENTION=short"}},
		{compose.ResumeOMP, true, "reload", []string{"PI_CACHE_RETENTION=long"}},
		{compose.ResumeOMP, false, "reload", []string{"PI_CACHE_RETENTION=short"}},
	} {
		t.Run(fmt.Sprintf("%s %t", test.kind, test.cache1H), func(t *testing.T) {
			refused := chatrouter.FakeAnswer{Exit: 1, Text: "no", Failed: true} // told is all this test reads
			answers := map[string]chatrouter.FakeAnswer{test.verb: refused}
			runtime, told := crosschatFake(t, answers)
			runtime.Config.OMP.Binary = "claude" // the one engine the fake machine has
			runtime.Config.OMPAccounts = []pfmconfig.OMPAccount{
				{ID: 1, Home: filepath.Join(runtime.Paths.Home, "agent")},
			}
			answers["status"] = chatrouter.FakeAnswer{JSON: map[string]any{
				"chat_id": "c1", "session_id": liveID, "name": "w1", "engine": "omp", "state": "ended",
				"directory": runtime.Paths.Home,
			}}
			var stdout, stderr strings.Builder
			openPickedRow(context.Background(), compose.Row{Kind: test.kind, ID: liveID, CWD: runtime.Paths.Home},
				1, test.cache1H, "", &stdout, &stderr, &runtime)
			calls := told()
			verb, args, _ := strings.Cut(strings.TrimSuffix(calls[len(calls)-1], " +launch"), " ")
			var launched struct {
				Env []string `json:"env"`
			}
			if err := json.Unmarshal([]byte(args), &launched); err != nil {
				t.Fatal(err)
			}
			if verb != test.verb || !slices.Equal(launched.Env, test.want) {
				t.Errorf("crosschat told %q\nstderr %s\nwant %s given %q", calls, stderr.String(), test.verb, test.want)
			}
		})
	}
}
