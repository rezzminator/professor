package chatrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const claudeID = "11111111-1111-4111-8111-111111111111"

// birthRig is a machine of two Claude accounts and one Codex account, over a crosschat answering in turn.
type birthRig struct {
	verbs    Verbs
	fake     *FakeCrosschat
	dir      string // the project folder
	warnings *bytes.Buffer
	spawned  []fleetdb.CommsEvent
	// moves holds each Herdr terminal Focused was asked about; shown is its answer.
	shown bool
}

// registerPlanners is what cmd/pfm's engines.go does, which a process may do once.
var registerPlanners = sync.OnceFunc(func() {
	action.RegisterPlanner(pfmengine.Claude, claudeengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.Codex, codexengine.HeadlessPlanner{})
	action.RegisterPlanner(pfmengine.OMP, ompengine.HeadlessPlanner{})
})

func bearing(t *testing.T, answers ...FakeAnswer) *birthRig {
	t.Helper()
	registerPlanners()
	t.Setenv(spawn.TestFreshSocketEnv, "cc-1-2-3")
	home := t.TempDir()
	codex := filepath.Join(home, ".codex")
	config := pfmconfig.Defaults(home, []string{
		filepath.Join(home, ".cc", "1", "projects"), filepath.Join(home, ".cc", "2", "projects"),
	}, codex)
	config.Claude.Binary, config.Codex.Binary = "claude", "codex"
	for _, account := range config.Accounts {
		if err := os.MkdirAll(account.ConfigDir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	config.CodexAccounts = []pfmconfig.CodexAccount{{ID: 1, Home: codex}}
	config.OMPAccounts = []pfmconfig.OMPAccount{{ID: 1, Home: filepath.Join(home, ".omp", "agent")}}
	if err := os.MkdirAll(codex, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "auth.json"), []byte(`{"OPENAI_API_KEY":"k"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runtime := &pfmconfig.Runtime{Config: config, Paths: paths.Values{
		Home: home, StateDB: filepath.Join(home, "state", "pfm.db"), SIDDir: filepath.Join(home, "sid"),
		TmuxDir: filepath.Join(home, "tmux"),
	}}
	rig := &birthRig{dir: t.TempDir(), warnings: &bytes.Buffer{}}
	rig.verbs, rig.fake = over(t, runtime, answers...)
	host := &deps.FakeRunner{}
	for _, name := range []string{"claude", "codex", "omp"} {
		host.ScriptLookPath(name, "/opt/"+name, nil)
	}
	rig.verbs.Runner = rig.fake.Runner(rig.verbs.Env.Get(EnvBin), host)
	rig.verbs.Warnings = rig.warnings
	rig.verbs.Record = func(_ context.Context, event fleetdb.CommsEvent) error {
		rig.spawned = append(rig.spawned, event)
		return nil
	}
	rig.verbs.Places = func(context.Context, *pfmconfig.Runtime) (*place.Fleet, error) { return &place.Fleet{}, nil }
	rig.verbs.Focused = func(context.Context, string, string) (bool, error) { return rig.shown, nil }
	return rig
}

// told is every tool call as `{tool} {args}`, a launch line cut to where it stands: its program, environment and
// engine arguments, which TestLaunch pins, read " +launch", and a prompt file reads as its text.
func (rig *birthRig) told(t *testing.T) []string {
	t.Helper()
	lines := []string{}
	for _, call := range rig.fake.Calls() {
		args := map[string]any{}
		if err := json.Unmarshal([]byte(call.Args), &args); err != nil {
			t.Fatal(err)
		}
		launch := ""
		if args["bin"] == rig.verbs.Runtime.Paths.SeatLauncher() {
			launch = " +launch"
			words, _ := args["args"].([]any)
			at := slices.Index(words, any("--"))
			if at < 0 {
				t.Errorf("%s hands its launch arguments over without --: %q", call.Tool, words)
			}
			args["args"] = words[:max(at, 0)]
			if at <= 0 {
				delete(args, "args")
			}
			delete(args, "bin")
			delete(args, "env")
		}
		line, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer(rig.dir, "{dir}", rig.verbs.Runtime.Paths.Home, "{home}").Replace(string(line))
		if call.Place != "" {
			launch += " at " + strings.ReplaceAll(call.Place, rig.verbs.Runtime.Paths.Home, "{home}")
		}
		lines = append(lines, call.Tool+" "+text+launch)
	}
	return lines
}

// becomes is argv up to its launch arguments with this rig's paths named, and the variables its --env flags name.
func (rig *birthRig) becomes(argv []string) (line string, names []string) {
	var words []string
	for at := 0; at < len(argv); at++ {
		if argv[at] == "--env" {
			at++
			names = append(names, argv[at])
			continue
		}
		words = append(words, argv[at])
		if argv[at] == "--" {
			break
		}
	}
	values := rig.verbs.Runtime.Paths
	return strings.NewReplacer(rig.verbs.Env.Get(EnvBin), "crosschat", values.SeatLauncher(), "{launcher}",
		rig.dir, "{dir}", values.Home, "{home}").Replace(strings.Join(words, " ")), names
}

func envNames(entries []string) []string {
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index], _, _ = strings.Cut(entry, "=")
	}
	return names
}

func inTmux() Terminal {
	return Terminal{Choice: spawn.BackendChoice{Backend: spawn.BackendTmux}, Socket: "cc-1-2-3"}
}

func inHerdr() Terminal {
	return Terminal{Choice: spawn.BackendChoice{Backend: spawn.BackendHerdr, HerdrSocket: "/h.sock"}}
}

func ownHerdrPane() Terminal {
	terminal := inHerdr()
	terminal.Choice.InPlace, terminal.Choice.HerdrPane = true, "w1:p1"
	return terminal
}

const tmuxPlace = " +launch at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3"

// A birth is one `new`, and what its first turn came to is told apart: at work, refused by the model server, held
// at a question, or never begun.
func TestNewStartsAChatAndTellsWhatItsPromptCameTo(t *testing.T) {
	born := func(extra map[string]any) FakeAnswer {
		row := map[string]any{"address": "w1", "chat_id": "c1", "terminal": "tmux:/run/cc-1-2-3:%0"}
		for key, value := range extra {
			row[key] = value
		}
		return FakeAnswer{JSON: row}
	}
	resolved := func(session, state string) FakeAnswer {
		return FakeAnswer{
			JSON: map[string]any{"chat_id": "c1", "session_id": session, "engine": "claude", "state": state},
		}
	}
	const (
		plain    = `new {"directory":"{dir}","engine":"claude","home":"{home}/.cc/1","json":true,"name":"w1","terminal":"tmux"}` + tmuxPlace
		asking   = `new {"args":["hi"],"directory":"{dir}","engine":"claude","home":"{home}/.cc/1","json":true,"name":"w1","settle":"1","terminal":"tmux","wait":"10"}` + tmuxPlace
		look     = `resolve {"args":["c1"]}`
		hereNew  = "crosschat new --bin {launcher} --directory {dir} --engine claude --here --home {home}/.cc/1 --name w1"
		openHint = `attach it and look: pfm chat open "w1"`
	)
	for _, test := range []struct {
		name     string
		request  NewRequest
		answers  []FakeAnswer
		want     []string
		wantErr  string // the chat was not started
		wantTurn string // TurnErr
		wantCode int
		reply    string
		run      string // Run up to its launch arguments, less its --env flags
	}{
		{name: "no prompt", answers: []FakeAnswer{born(nil)}, want: []string{plain}},
		{name: "answered", request: NewRequest{Prompt: "hi"}, answers: []FakeAnswer{born(map[string]any{"outcome": "answered"})}, want: []string{asking}},
		{name: "still at work", request: NewRequest{Prompt: "hi"}, answers: []FakeAnswer{born(map[string]any{"outcome": "timeout"})}, want: []string{asking}},
		{
			name: "refused by the model server", request: NewRequest{Prompt: "hi"}, want: []string{asking},
			answers:  []FakeAnswer{born(map[string]any{"outcome": "turn_error", "error": "overloaded"})},
			wantTurn: "w1's first turn ended on an API error (overloaded) — the model server refused the prompt; " + openHint,
			wantCode: 8,
		},
		{
			name: "held at a question", request: NewRequest{Prompt: "hi"}, want: []string{asking},
			answers: []FakeAnswer{born(map[string]any{"outcome": "undelivered", "error": "folder trust"})},
			wantTurn: "w1 is alive, held at a question: folder trust; open it with `pfm chat open w1` and answer it; " +
				"pfm left it unanswered",
			wantCode: 6,
		},
		{
			name: "ended before it answered", request: NewRequest{Prompt: "hi"},
			answers: []FakeAnswer{born(map[string]any{"outcome": "ended"})}, want: []string{asking},
			wantTurn: "w1 received its prompt and died before replying", wantCode: 3,
		},
		{
			name: "ended while awaited", request: NewRequest{Prompt: "-x", Await: true, Settle: 4},
			answers: []FakeAnswer{born(map[string]any{"outcome": "ended"})},
			want: []string{
				`new {"directory":"{dir}","engine":"claude","home":"{home}/.cc/1","json":true,"name":"w1","prompt-file":"-x",` +
					`"settle":"4","terminal":"tmux","wait":"0"}` + tmuxPlace,
			},
			wantTurn: "w1 ended before it answered", wantCode: 3,
		},
		{
			name: "a slow engine that begins", request: NewRequest{Prompt: "hi"},
			answers: []FakeAnswer{
				born(map[string]any{"outcome": "undelivered"}), resolved("pending:c1", "working"), resolved("s1", "working"),
			},
			want: []string{asking, look, look},
		},
		{
			name: "one that ended", request: NewRequest{Prompt: "hi"}, want: []string{asking, look},
			answers:  []FakeAnswer{born(map[string]any{"outcome": "undelivered"}), resolved("pending:c1", "ended")},
			wantTurn: "w1 received its prompt and died before replying", wantCode: 3,
		},
		{
			name: "a prompt like a flag, awaited", request: NewRequest{Prompt: "-x now", Await: true, Timeout: 0, Settle: 4},
			answers: []FakeAnswer{born(map[string]any{"outcome": "answered", "answer": "pong"})}, reply: "pong",
			want: []string{
				`new {"directory":"{dir}","engine":"claude","home":"{home}/.cc/1","json":true,"name":"w1","prompt-file":"-x now",` +
					`"settle":"4","terminal":"tmux","wait":"0"}` + tmuxPlace,
			},
		},
		{
			name: "attached in Herdr, on account 2", answers: []FakeAnswer{born(nil)},
			request: NewRequest{LaunchInput: LaunchInput{Account: 2, Model: "opus", Effort: "high"}, Terminal: inHerdr(), Attach: true},
			want: []string{
				`new {"attach":true,"directory":"{dir}","effort":"high","engine":"claude","home":"{home}/.cc/2","json":true,` +
					`"model":"opus","name":"w1","terminal":"herdr"} +launch at HERDR_SOCKET_PATH=/h.sock`,
			},
		},
		{
			name: "in the caller's own Herdr pane", request: NewRequest{Terminal: ownHerdrPane(), Attach: true},
			want: []string{}, run: hereNew + " --",
		},
		{
			name:    "in that pane, with a prompt like a flag, told to nobody",
			request: NewRequest{Terminal: ownHerdrPane(), Attach: true, Prompt: "--x now"},
			want:    []string{}, run: hereNew + "  --x now --",
		},
		{
			name: "refused by crosschat", answers: []FakeAnswer{{Exit: 1, Text: "crosschat: new: no terminal", Failed: true}},
			want: []string{plain}, wantErr: "new: no terminal",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var rig *birthRig
			file := ""
			rig = bearing(t, test.answers...)
			answer := rig.fake.Answer
			rig.fake.Answer = func(call FakeCall) FakeAnswer { // the prompt file lives as long as the call
				var args struct {
					File string `json:"prompt-file"`
				}
				if err := json.Unmarshal([]byte(call.Args), &args); err != nil {
					t.Error(err)
				}
				if args.File != "" {
					body, err := os.ReadFile(args.File)
					if err != nil {
						t.Error(err)
					}
					file = args.File
					call.Args = strings.ReplaceAll(call.Args, file, string(body))
				}
				return answer(call)
			}
			request := test.request
			request.Engine, request.Directory, request.Name = pfmengine.Claude, rig.dir, "w1"
			if request.Account == 0 {
				request.Account = 1
			}
			if request.Terminal.Choice.Backend == "" {
				request.Terminal = inTmux()
			}
			fake := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			request.Clock, request.Parent = fake, "s-parent"
			var got Born
			var err error
			testwait.Drive(
				t,
				"the birth to be told",
				fake,
				func() { got, err = rig.verbs.New(testwait.Context(t), request) },
			)
			told := rig.told(t)
			if file != "" {
				if _, statErr := os.Stat(file); !os.IsNotExist(statErr) {
					t.Errorf("the prompt file outlived the birth: %v", statErr)
				}
				told[0] = strings.ReplaceAll(
					told[0],
					strings.ReplaceAll(file, rig.verbs.Runtime.Paths.Home, "{home}"),
					request.Prompt,
				)
			}
			_, code, turn := refused(got.TurnErr)
			if errText(err) != test.wantErr || turn != test.wantTurn || code != test.wantCode ||
				got.Turn.Answer != test.reply || !reflect.DeepEqual(told, test.want) {
				t.Fatalf("New = %q, turn %q (%d) %q\ntold %q\nwant %q, turn %q (%d) %q\ntold %q",
					errText(err), turn, code, got.Turn.Answer, told,
					test.wantErr, test.wantTurn, test.wantCode, test.reply, test.want)
			}
			if test.wantErr != "" {
				if len(rig.spawned) != 0 {
					t.Fatalf("a chat never started is in the ledger: %+v", rig.spawned)
				}
				return
			}
			chatID, seat := "c1", chat.CallTarget{Backend: "tmux", SocketPath: "/run/cc-1-2-3", Pane: "%0"}
			if test.run != "" {
				chatID, seat = "", chat.CallTarget{Backend: "herdr", SocketPath: "/h.sock", Pane: "w1:p1"}
				if _, err := readCommand(got.Run[1:]); err != nil {
					t.Error(err)
				}
				run, names := rig.becomes(got.Run)
				held := []string{"HERDR_SOCKET_PATH"}
				if got.Env[0] != "HERDR_SOCKET_PATH=/h.sock" || run != test.run || got.Dir != rig.dir {
					t.Errorf("the pane runs %q in %s under %q, want %q in %s", run, got.Dir, got.Env, test.run, rig.dir)
				}
				if held = append(held, names...); !slices.Equal(envNames(got.Env), held) || len(names) == 0 {
					t.Errorf("the pane's environment sets %q, want what the command names, %q", envNames(got.Env), held)
				}
			}
			ledger := []fleetdb.CommsEvent{{
				AtNS: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano(), Kind: fleetdb.KindSpawn,
				SenderSession: "s-parent", Target: "w1", ReceiverSocket: seat.SocketPath, ReceiverPane: seat.Pane,
				Message: request.Prompt,
			}}
			if got.ChatID != chatID || got.Seat != seat || !reflect.DeepEqual(rig.spawned, ledger) {
				t.Fatalf("born %q at %+v, ledger %+v\nwant %q at %+v, ledger %+v",
					got.ChatID, got.Seat, rig.spawned, chatID, seat, ledger)
			}
		})
	}
}

// status is crosschat's stored row of a chat.
func status(extra map[string]any) FakeAnswer {
	row := map[string]any{
		"address": "w1", "chat_id": "c1", "session_id": claudeID, "engine": "claude", "name": "w1", "state": "idle",
		"terminal": "tmux:/run/cc-9:%0",
	}
	for key, value := range extra {
		row[key] = value
	}
	return FakeAnswer{JSON: row}
}
