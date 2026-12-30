package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// adopted records the servers the launcher makes the fleet's.
type adopted struct {
	specs []spawn.ChatServer
	panes []string
}

func (servers *adopted) AdoptServer(_ context.Context, spec spawn.ChatServer, pane string) error {
	servers.specs, servers.panes = append(servers.specs, spec), append(servers.panes, pane)
	return nil
}

const (
	seatChat   = "a1000000-1111-4111-8111-111111111111"
	seatParent = "b2000000-2222-4222-8222-222222222222"
)

// The launcher keeps the account, cache mode, space, parent and server of the chat it starts, and becomes the
// engine crosschat asked for.
func TestSeatEngineKeepsTheChatAndBecomesItsEngine(t *testing.T) {
	type kept struct {
		launch   *fleetdb.Launch // by session of the row below
		space    string
		children []string // the parent's
		branch   string   // the parent this server's chat is a fork of
		seat     string   // the tmux server its seat names
		adopted  []spawn.ChatServer
	}
	claude := chatrouter.SeatRecipe{
		Engine: pfmengine.Claude, Binary: "claude", Name: "w1", Terminal: spawn.BackendTmux,
		Env: []string{"CLAUDE_CONFIG_DIR", "CACHE_LIVE_CONTROL_MAIN_TTL"},
	}
	server := spawn.ChatServer{Socket: "cc-1-2-3", ChatName: "w1", Unnamed: "Claude", Width: 220, Height: 50}
	codexServer := server
	codexServer.Unnamed = "Codex"
	for _, test := range []struct {
		name       string
		change     func(*chatrouter.SeatRecipe)
		args       []string
		prompted   bool // the chat has a conversation on disk
		killed     bool
		socket     string
		raw        string // the recipe as it stands, in place of one
		cache      string
		session    string // seatChat when empty
		want       kept
		wantArgs   []string // args when nil
		wantRan    []string // in place of the engine and wantArgs, {self} being this binary and {tmux} the server
		wantCode   int
		wantStderr string
	}{
		{
			name: "a new chat", args: []string{"--session-id", seatChat, "hi"}, cache: "1h",
			change: func(recipe *chatrouter.SeatRecipe) { recipe.Space, recipe.Parent = "glass", seatParent },
			want: kept{
				launch: &fleetdb.Launch{Account: 2, Cache1H: true}, space: "glass", children: []string{"cc-1-2-3"},
				seat: "cc-1-2-3", adopted: []spawn.ChatServer{server},
			},
		},
		{
			name: "a fork", args: []string{"--resume", seatParent, "--fork-session", "--session-id", seatChat}, cache: "5m",
			change: func(recipe *chatrouter.SeatRecipe) { recipe.BranchOf = seatParent },
			want: kept{
				launch: &fleetdb.Launch{Account: 2}, branch: seatParent, seat: "cc-1-2-3", adopted: []spawn.ChatServer{server},
			},
		},
		{
			name: "a stored chat, whose space is its own by now", args: []string{"--resume", seatChat}, prompted: true, cache: "1h",
			change: func(recipe *chatrouter.SeatRecipe) { recipe.Space, recipe.Automatic = "glass", true },
			want: kept{
				launch: &fleetdb.Launch{Account: 2, Cache1H: true}, seat: "cc-1-2-3",
				adopted: []spawn.ChatServer{{
					Socket: "cc-1-2-3", ChatName: "w1", Unnamed: "Claude", ChatNameAutomatic: true, Width: 220, Height: 50,
				}},
			},
		},
		{
			name: "a stored chat never prompted", args: []string{"--resume", seatChat, "--verbose"}, cache: "1h",
			wantArgs: []string{"--session-id", seatChat, "--verbose"},
			want:     kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}, seat: "cc-1-2-3", adopted: []spawn.ChatServer{server}},
		},
		{
			name: "a stored chat a person resumes, never prompted", cache: "1h",
			args: []string{"--remote-control", "--resume", seatChat},
			want: kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}, seat: "cc-1-2-3", adopted: []spawn.ChatServer{server}},
		},
		{
			name: "Claude Code itself, tied to its terminal", args: []string{"--session-id", seatChat, "it's"}, cache: "1h",
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Binary, recipe.Real, recipe.Tied = "/opt/claude", true, true
			},
			want: kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}, seat: "cc-1-2-3", adopted: []spawn.ChatServer{
				{Socket: "cc-1-2-3", ChatName: "w1", Unnamed: "Claude", Width: 220, Height: 50, Tied: true},
			}},
			wantRan: []string{
				"{self}", "{self}", "internal", "launch", "--real", "/opt/claude", "--", "--session-id", seatChat, "it's",
			},
		},
		{
			name: "a launcher waiting for its end", args: []string{"--session-id", seatChat, "it's"}, cache: "1h",
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Waiter = &chatrouter.SeatWaiter{Start: "go", Done: "end", Status: "/s/status"}
			},
			want: kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}, seat: "cc-1-2-3", adopted: []spawn.ChatServer{server}},
			wantRan: []string{
				"/bin/sh", "sh", "-c", "TMUX= '/opt/tmux' -S '{tmux}' wait-for 'go' || exit $?; " +
					`'/opt/claude' '--session-id' '` + seatChat + `' 'it'"'"'s'; rc=$?; umask 077; ` +
					`printf '%s\n' "$rc" > '/s/status'; write_rc=$?; ` +
					"TMUX= '/opt/tmux' -S '{tmux}' wait-for -S 'end'; signal_rc=$?; " +
					`if [ "$write_rc" -ne 0 ]; then exit "$write_rc"; fi; ` +
					`if [ "$signal_rc" -ne 0 ]; then exit "$signal_rc"; fi; exit "$rc"`,
			},
		},
		{
			name: "a stored Codex chat a person resumes", args: []string{"--yolo", "resume", seatChat, "go on"},
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
			want: kept{launch: &fleetdb.Launch{Engine: pfmengine.Codex, Account: 1}, adopted: []spawn.ChatServer{codexServer}},
		},
		{
			name: "a new Codex chat, kept by crosschat's id", args: []string{"--yolo"}, session: "chat-1",
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
			want: kept{launch: &fleetdb.Launch{Engine: pfmengine.Codex, Account: 1}, adopted: []spawn.ChatServer{codexServer}},
		},
		{
			name: "the app server of a Codex chat, which is no chat", session: "chat-1",
			args: []string{"-c", "k=v", "app-server", "--listen", "unix:///s"},
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
		},
		{
			name: "the app server of a Codex chat crosschat starts by its own settings", raw: "-", session: "chat-1",
			args:     []string{"--engine", "codex", "app-server", "--listen", "unix:///s"},
			change:   func(recipe *chatrouter.SeatRecipe) { recipe.Engine, recipe.Binary = pfmengine.Codex, "codex" },
			wantArgs: []string{"app-server", "--listen", "unix:///s"},
		},
		{
			name: "a new Codex chat on that server", args: []string{"--remote", "unix:///s", "--yolo"}, session: "chat-1",
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
			want: kept{launch: &fleetdb.Launch{Engine: pfmengine.Codex, Account: 1}, adopted: []spawn.ChatServer{codexServer}},
		},
		{
			name: "a stored Codex chat on that server", args: []string{"resume", seatChat, "--remote", "unix:///s"},
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
			want: kept{launch: &fleetdb.Launch{Engine: pfmengine.Codex, Account: 1}, adopted: []spawn.ChatServer{codexServer}},
		},
		{
			name: "in a server of another", args: []string{"--session-id", seatChat}, socket: "default", cache: "1h",
			change: func(recipe *chatrouter.SeatRecipe) { recipe.Parent = seatParent },
			want:   kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}},
		},
		{
			name: "one turn of a closed Herdr chat, woken from another chat's pane", cache: "1h", prompted: true,
			args:   []string{"-p", "--output-format", "json", "--resume", seatChat, "tick"},
			change: func(recipe *chatrouter.SeatRecipe) { recipe.Terminal = spawn.BackendHerdr },
			want:   kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}},
		},
		{
			name: "one turn of a closed tmux chat, woken from another chat's pane", cache: "1h", prompted: true,
			args: []string{"-p", "--output-format", "json", "--resume", seatChat, "tick"},
			want: kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}},
		},
		{
			name: "one turn of a killed Codex chat, which it brings back", args: []string{"exec", "resume", seatChat, "tick"},
			killed: true,
			change: func(recipe *chatrouter.SeatRecipe) {
				recipe.Engine, recipe.Binary, recipe.Env = pfmengine.Codex, "codex", []string{"CODEX_HOME"}
			},
			want: kept{launch: &fleetdb.Launch{Engine: pfmengine.Codex, Account: 1}},
		},
		{
			name: "a chat crosschat starts by its own settings", raw: "-", socket: "crosschat", cache: "5m",
			args: []string{"--engine", "claude", "--session-id", seatChat, "-n", "w1", "--", "hi"},
			want: kept{launch: &fleetdb.Launch{Account: 1, Cache1H: true}},
			wantArgs: []string{
				"--remote-control", "w1", "--settings", "{settings}", "--allow-dangerously-skip-permissions",
				"--dangerously-skip-permissions", "--session-id", seatChat, "-n", "w1", "--", "hi",
			},
		},
		{
			name: "one it asks an engine pfm has not", raw: "-", args: []string{"--engine", "gemini"}, wantCode: 1,
			wantStderr: "pfm internal seat-engine: unknown engine \"gemini\" (want cc/claude, cx/codex, om/omp, ox/opencode)\n",
		},
		{
			name: "no recipe", raw: "-", args: []string{"--session-id", seatChat}, wantCode: 1,
			wantStderr: "pfm internal seat-engine: PFM_SEAT_RECIPE names no engine\n",
		},
		{
			name: "a recipe of nothing", raw: "{}", args: []string{"--session-id", seatChat}, wantCode: 1,
			wantStderr: "pfm internal seat-engine: PFM_SEAT_RECIPE names no engine\n",
		},
		{
			name: "no engine on this machine", args: []string{"--session-id", seatChat}, socket: "default", cache: "1h",
			change:     func(recipe *chatrouter.SeatRecipe) { recipe.Binary = "gone" },
			want:       kept{launch: &fleetdb.Launch{Account: 2, Cache1H: true}},
			wantCode:   1,
			wantStderr: "pfm internal seat-engine: find gone: not found\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			testjail.Fleet(t)
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			home := t.TempDir()
			machine := config.Defaults(home, []string{
				filepath.Join(home, ".cc", "1", "projects"), filepath.Join(home, ".cc", "2", "projects"),
			}, filepath.Join(home, ".codex"))
			for _, dir := range []string{".codex", ".cc/1"} {
				if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := atomicfile.Write(
				filepath.Join(home, ".codex", "auth.json"),
				[]byte(`{"OPENAI_API_KEY":"k"}`),
				0o600,
			); err != nil {
				t.Fatal(err)
			}
			machine.CodexAccounts = []config.CodexAccount{{ID: 1, Home: filepath.Join(home, ".codex")}}
			machine.Claude.SystemPrompt = config.SystemPromptProduction // no fleet prompt is staged here
			if test.prompted {
				path := filepath.Join(home, ".cc", "2", "projects", "-p", seatChat+".jsonl")
				if err := atomicfile.Write(path, []byte("{}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			recipe := claude
			if test.change != nil {
				test.change(&recipe)
			}
			raw, err := json.Marshal(recipe)
			if err != nil {
				t.Fatal(err)
			}
			socket := test.socket
			if socket == "" {
				socket = "cc-1-2-3"
			}
			environment := map[string]string{
				chatrouter.EnvSeatRecipe: string(raw), paths.EnvCrosschatChat: "chat-1",
				"TMUX": filepath.Join(values.TmuxDir, socket) + ",1,0", "TMUX_PANE": "%0",
				"CACHE_LIVE_CONTROL_MAIN_TTL": test.cache, "CODEX_HOME": filepath.Join(home, ".codex"),
				"CLAUDE_CONFIG_DIR": filepath.Join(home, ".cc", "2"),
			}
			switch test.raw {
			case "":
			case "-":
				delete(environment, chatrouter.EnvSeatRecipe)
			default:
				environment[chatrouter.EnvSeatRecipe] = test.raw
			}
			t.Setenv(chatrouter.EnvSeatRecipe, environment[chatrouter.EnvSeatRecipe])
			// A tmux chat asked for by a Codex tool call in a Herdr pane is neither's.
			t.Setenv(herdr.EnvPane, "w1:p1")
			t.Setenv("CODEX_TOOL_CALL_ID", "call-1")
			t.Setenv("NO_COLOR", "1")
			host := &deps.FakeRunner{}
			host.ScriptLookPath("claude", "/opt/claude", nil)
			host.ScriptLookPath("/opt/claude", "/opt/claude", nil)
			host.ScriptLookPath("codex", "/opt/codex", nil)
			host.ScriptLookPath("tmux", "/opt/tmux", nil)
			host.ScriptLookPath("sh", "/bin/sh", nil)
			host.ScriptLookPath("gone", "", errors.New("not found"))
			var ran, environ []string
			previous := LaunchExec
			LaunchExec = func(path string, argv, env []string) error {
				ran, environ = append([]string{path}, argv...), env
				return nil
			}
			t.Cleanup(func() { LaunchExec = previous })
			servers := &adopted{}
			var stderr bytes.Buffer
			ledger := chatrouter.Verbs{Warnings: io.Discard}
			if test.killed {
				if err := os.MkdirAll(environment["CODEX_HOME"], 0o700); err != nil {
					t.Fatal(err)
				}
				if err := ledger.LedgerKill(context.Background(), seatChat); err != nil {
					t.Fatal(err)
				}
			}
			code := seatEngineWith(test.args, &stderr, config.Runtime{Paths: values, Config: machine},
				&paths.MapEnv{Values: environment}, servers, host)
			if code != test.wantCode || stderr.String() != test.wantStderr {
				t.Fatalf("seat-engine = %d %q, want %d %q", code, stderr.String(), test.wantCode, test.wantStderr)
			}

			if test.killed {
				if still, err := ledger.LedgerUnkill(context.Background(), seatChat); err != nil || still {
					t.Errorf("the chat after its turn: killed %v, %v; want it back", still, err)
				}
			}

			session := seatChat
			if test.session != "" {
				session = test.session
			}
			got := kept{adopted: servers.specs}
			launches, err := fleetdb.OpenLaunches(context.Background(), values)
			if err != nil {
				t.Fatal(err)
			}
			launch, err := launches.LaunchFor(context.Background(), session)
			if err == nil {
				got.launch = &fleetdb.Launch{Engine: launch.Engine, Account: launch.Account, Cache1H: launch.Cache1H}
			} else if !errors.Is(err, fleetdb.ErrNoLaunch) {
				t.Fatal(err)
			}
			state := fleetdb.OpenSharedState(context.Background(), values)
			spaces, spacesErr := state.Spaces(context.Background())
			children, _, childrenErr := state.Children(context.Background(), fleetdb.KindNew, seatParent)
			branches, branchesErr := state.BranchSeats(context.Background())
			seat, found, seatErr := state.SeatBySession(context.Background(), session)
			if err := errors.Join(
				spacesErr,
				childrenErr,
				branchesErr,
				seatErr,
				state.Close(),
				launches.Close(),
			); err != nil {
				t.Fatal(err)
			}
			got.space, got.branch = spaces[session].Space, branches["cc-1-2-3"].Parent
			if len(children) != 0 {
				got.children = children
			}
			if found {
				got.seat = filepath.Base(seat.TmuxSocket)
			}
			want := test.want
			if want.launch != nil && want.launch.Engine == "" {
				want.launch.Engine = pfmengine.Claude
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("kept %+v (launch %+v)\nwant %+v (launch %+v)", got, got.launch, want, want.launch)
			}
			if test.wantCode != 0 {
				if ran != nil {
					t.Fatalf("the launcher refused and yet started %q", ran)
				}
				return
			}
			wantArgs := test.wantArgs
			if wantArgs == nil {
				wantArgs = test.args
			}
			wantRan := append([]string{"/opt/" + recipe.Binary, recipe.Binary}, wantArgs...)
			if test.wantRan != nil {
				wantRan = slices.Clone(test.wantRan)
				names := strings.NewReplacer("{self}", os.Args[0], "{tmux}", filepath.Join(values.TmuxDir, socket))
				for index := range wantRan {
					wantRan[index] = names.Replace(wantRan[index])
				}
			}
			if at := slices.Index(ran, "--settings"); at >= 0 && json.Valid([]byte(ran[at+1])) {
				ran[at+1] = "{settings}"
			}
			if !slices.Equal(ran, wantRan) {
				t.Errorf("started %q, want %q", ran, wantRan)
			}
			held := map[string]string{}
			for _, entry := range environ {
				name, value, _ := strings.Cut(entry, "=")
				if slices.Contains([]string{
					claudelaunch.LaunchPassThroughEnv,
					chatrouter.EnvSeatRecipe,
					herdr.EnvPane,
					"CODEX_TOOL_CALL_ID",
					"NO_COLOR",
				}, name) {
					held[name] = value
				}
			}
			wantHeld := map[string]string{claudelaunch.LaunchPassThroughEnv: "1"}
			if slices.Contains(test.args, codexServerVerb) { // the chat's hooks run in it and find the pane by it
				wantHeld = map[string]string{herdr.EnvPane: "w1:p1"}
			}
			if !reflect.DeepEqual(held, wantHeld) {
				t.Errorf("the engine's environment holds %v of its launcher's, want %v", held, wantHeld)
			}
		})
	}
}
