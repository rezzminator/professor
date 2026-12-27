package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// typing is a machine of two Claude accounts and one Codex account where a person types an engine at a terminal
// in dir, over a crosschat that starts every chat it is asked for.
type typing struct {
	home, dir, crosschat string
	runtime              config.Runtime
	fake                 *chatrouter.FakeCrosschat
	runner               deps.Runner
	env                  map[string]string
	ran                  []string // what the process became, nil for nothing
	environ              []string
	stdout, stderr       bytes.Buffer
	help                 deps.RunResult // what /opt/claude --help answers
	helped               int            // how often it was asked
}

// typeIn is a typing whose chats go where choice says, by the environment when it is nil.
func typeIn(t *testing.T, choice *spawn.BackendChoice) *typing {
	t.Helper()
	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	rig := &typing{home: values.Home, dir: filepath.Join(t.TempDir(), "demo")}
	rig.runtime = config.Runtime{Paths: values, Config: config.Defaults(rig.home, []string{
		filepath.Join(rig.home, ".cc", "1", "projects"), filepath.Join(rig.home, ".cc", "2", "projects"),
	}, filepath.Join(rig.home, ".codex"))}
	rig.runtime.Config.CodexAccounts = []config.CodexAccount{{ID: 1, Home: filepath.Join(rig.home, ".codex")}}
	rig.runtime.Config.Claude.SystemPrompt = config.SystemPromptProduction
	for _, account := range rig.runtime.Config.Accounts {
		if err := os.MkdirAll(account.ConfigDir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range append(herdr.PaneEnv(),
		"TMUX", "TMUX_PANE", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "PFM_LAUNCH_PASSTHROUGH") {
		t.Setenv(name, "")
	}
	auth := filepath.Join(rig.home, ".codex", "auth.json")
	if err := atomicfile.Write(auth, []byte(`{"OPENAI_API_KEY":"k"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(spawn.TestFreshSocketEnv, "cc-1-2-3")
	// The person's own shell for Claude's Bash tool: usable, so the launch keeps it and the recipe carries it.
	shell := filepath.Join(rig.home, "bin", "bash")
	if err := os.MkdirAll(filepath.Dir(shell), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(shell, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_SHELL", shell)
	// A project of its own, whatever holds the temp directory.
	if err := os.MkdirAll(filepath.Join(rig.dir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(rig.dir)
	rig.crosschat = filepath.Join(rig.home, "bin", "crosschat")
	if err := os.MkdirAll(filepath.Dir(rig.crosschat), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(rig.crosschat, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	rig.env = map[string]string{chatrouter.EnvBin: rig.crosschat}
	rig.fake = &chatrouter.FakeCrosschat{Answer: func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "chat-1"}}
	}}
	host := &deps.FakeRunner{}
	host.ScriptLookPath("codex", "/opt/codex", nil)
	host.Handle([]string{"/opt/claude", "--help"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		rig.helped++
		if !slices.Contains(call.Opts.Env, "DISABLE_AUTOUPDATER=1") {
			t.Error("Claude Code is asked for its help with its updater on")
		}
		return rig.help, nil
	})
	rig.help.Stdout = []byte(
		"Usage: claude [options] [command] [prompt]\n\nCommands:\n  mcp      Configure MCP servers\n",
	)
	rig.runner = rig.fake.Runner(rig.crosschat, host)
	previousExec, previousContext, previousTerminal := LaunchExec, launchContext, typedAtTerminal
	t.Cleanup(func() { LaunchExec, launchContext, typedAtTerminal = previousExec, previousContext, previousTerminal })
	LaunchExec = func(path string, argv, environ []string) error {
		if path != argv[0] {
			t.Errorf("the process became %s as %q", path, argv)
		}
		rig.ran, rig.environ = slices.Clone(argv), slices.Clone(environ)
		return nil
	}
	typedAtTerminal = func() bool { return true }
	if choice != nil {
		launchContext = func() context.Context { return chat.WithPlacement(context.Background(), *choice) }
	}
	return rig
}

func (rig *typing) claude(args ...string) int {
	return LaunchWith(append([]string{"--real", "/opt/claude", "--cwd", rig.dir, "--"}, args...),
		&rig.stdout, &rig.stderr, rig.runtime, &paths.MapEnv{Values: rig.env}, rig.runner)
}

func (rig *typing) codex(args ...string) int {
	return CodexTyped(args, &rig.stdout, &rig.stderr, rig.runtime, &paths.MapEnv{Values: rig.env}, rig.runner)
}

// line is words as the tests spell them: the rig's paths by name and each generated payload cut to its flag's.
func (rig *typing) line(words []string) string {
	words = slices.Clone(words)
	for index := range words[:max(len(words)-1, 0)] {
		if words[index] == "--settings" || words[index] == "--mcp-config" {
			words[index+1] = "{" + strings.TrimPrefix(words[index], "--") + "}"
		}
	}
	return strings.NewReplacer(rig.crosschat, "crosschat", rig.runtime.Paths.SeatLauncher(), "{launcher}",
		rig.home, "{home}", rig.dir, "{dir}").Replace(strings.Join(words, " "))
}

// recipe is what the chat's launcher is handed, less the unset names, and the value each --env name travels with.
func (rig *typing) recipe(t *testing.T) (recipe chatrouter.SeatRecipe, values map[string]string) {
	t.Helper()
	environ := map[string]string{}
	for _, entry := range rig.environ {
		name, value, _ := strings.Cut(entry, "=")
		environ[name] = value
	}
	values = map[string]string{}
	fence := slices.Index(rig.ran, "--")
	for index, word := range rig.ran[:max(fence, 0)] {
		if word != "--env" {
			continue
		}
		name := rig.ran[index+1]
		value, found := environ[name]
		if !found {
			t.Errorf("--env %s names a variable the process does not hold", name)
		}
		values[name] = strings.ReplaceAll(value, rig.home, "{home}")
	}
	recipe, err := chatrouter.DecodeSeatRecipe(environ[chatrouter.EnvSeatRecipe])
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(recipe.Unset, "CLAUDECODE") {
		t.Errorf("the recipe unsets %q, want the inherited engine's names", recipe.Unset)
	}
	recipe.Unset = nil
	delete(values, chatrouter.EnvSeatRecipe)
	return recipe, values
}

const (
	typedSession = "44444444-4444-4444-8444-444444444444"
	claudeEnvs   = "--env PATH --env CLAUDE_CODE_SHELL --env CLAUDE_CONFIG_DIR --env CACHE_LIVE_CONTROL_MAIN_TTL " +
		"--env PFM_COST_LEDGER --env PFM_STATE_DB --env PFM_SEAT_RECIPE "
	claudeOwn = " -- --remote-control --settings {settings}"
)

// A typed chat is crosschat's to start: this process becomes crosschat, in its own Herdr pane or as the client of
// the chat's tmux server, with pfm's part after the fence, the person's words as typed, each as one --first, and
// the environment by name alone.
func TestATypedChatBecomesCrosschat(t *testing.T) {
	idleProcessClock(t)
	inPane := &spawn.BackendChoice{
		Backend: spawn.BackendHerdr, HerdrSocket: "/h.sock", HerdrPane: "w1:p1", HerdrWorkspace: "w1", InPlace: true,
		Places: func(context.Context) (*place.Fleet, error) { return &place.Fleet{}, nil },
	}
	claudeRecipe := func(change func(*chatrouter.SeatRecipe)) chatrouter.SeatRecipe {
		recipe := chatrouter.SeatRecipe{
			Engine:     pfmengine.Claude,
			Binary:     "/opt/claude",
			Terminal:   spawn.BackendTmux,
			CostLedger: true,
			Real:       true,
			Env: []string{
				"PATH",
				"CLAUDE_CODE_SHELL",
				"CLAUDE_CONFIG_DIR",
				"CACHE_LIVE_CONTROL_MAIN_TTL",
				"PFM_COST_LEDGER",
				"PFM_STATE_DB",
			},
		}
		if change != nil {
			change(&recipe)
		}
		return recipe
	}
	codexRecipe := func(terminal string, names ...string) chatrouter.SeatRecipe {
		return chatrouter.SeatRecipe{Engine: pfmengine.Codex, Binary: "/opt/codex", Terminal: terminal, Env: names}
	}
	const tmuxClaude = "crosschat new --attach --bin {launcher} --directory {dir} --engine claude " + claudeEnvs
	const tmuxPlace = "CROSSCHAT_TMUX_SOCKET={tmux}/cc-1-2-3"
	for _, test := range []struct {
		name   string
		choice *spawn.BackendChoice
		codex  bool
		env    map[string]string
		setup  func(t *testing.T, rig *typing)
		words  []string
		want   string
		place  string // the variable that tells crosschat which server the chat lives in
		recipe chatrouter.SeatRecipe
		values map[string]string // some of the environment travelling by name
	}{
		{
			name: "nothing typed", place: tmuxPlace, recipe: claudeRecipe(nil),
			want: tmuxClaude + "--home {home}/.cc/1 --terminal tmux" + claudeOwn,
			values: map[string]string{
				"CLAUDE_CONFIG_DIR": "{home}/.cc/1", "CACHE_LIVE_CONTROL_MAIN_TTL": "1h",
			},
		},
		{
			name: "flags and a prompt", place: tmuxPlace, recipe: claudeRecipe(nil),
			words: []string{"--model", "opus", "--", "--fix 'it'\nnow"},
			want: tmuxClaude + "--first --model --first opus --first -- --first --fix 'it'\nnow " +
				"--home {home}/.cc/1 --terminal tmux" + claudeOwn,
		},
		{
			name: "settings of their own are laid into pfm's", place: tmuxPlace, recipe: claudeRecipe(nil),
			words: []string{"--settings", `{"outputStyle":"mine"}`, "hi"},
			want:  tmuxClaude + "--first hi --home {home}/.cc/1 --terminal tmux" + claudeOwn,
		},
		{
			name: "resume by id", place: tmuxPlace, recipe: claudeRecipe(nil), words: []string{"--resume", typedSession},
			want: tmuxClaude + "--first --resume --first " + typedSession + " --home {home}/.cc/1 --terminal tmux" + claudeOwn,
		},
		{
			name: "continue", place: tmuxPlace, recipe: claudeRecipe(nil), words: []string{"-c"},
			want: tmuxClaude + "--first -c --home {home}/.cc/1 --terminal tmux" + claudeOwn,
		},
		{
			name: "nested in a tmux of the person's, on the account of the shell", place: tmuxPlace,
			env: map[string]string{"TMUX": "/tmp/tmux-1/default,1,0"},
			setup: func(t *testing.T, rig *typing) {
				t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(rig.home, ".cc", "2"))
				launchContext = func() context.Context {
					return chat.WithPlacement(context.Background(), spawn.BackendChoice{Backend: spawn.BackendTmux})
				}
			},
			recipe: claudeRecipe(func(recipe *chatrouter.SeatRecipe) { recipe.Tied = true }),
			want:   tmuxClaude + "--home {home}/.cc/2 --terminal tmux" + claudeOwn,
			values: map[string]string{"CLAUDE_CONFIG_DIR": "{home}/.cc/2"},
		},
		{
			name: "in its own Herdr pane", choice: inPane, place: "HERDR_SOCKET_PATH=/h.sock",
			words:  []string{"--resume", typedSession},
			recipe: claudeRecipe(func(recipe *chatrouter.SeatRecipe) { recipe.Terminal = spawn.BackendHerdr }),
			want: "crosschat new --bin {launcher} --directory {dir} --engine claude " + claudeEnvs +
				"--first --resume --first " + typedSession + " --here --home {home}/.cc/1" + claudeOwn,
		},
		{
			name: "cx with a prompt", codex: true, place: tmuxPlace, words: []string{"-m", "gpt-5", "fix it"},
			env:    map[string]string{"CODEX_HOME": "/codex/mine"},
			recipe: codexRecipe(spawn.BackendTmux),
			want: "crosschat new --attach --bin {launcher} --directory {dir} --engine codex --env PFM_SEAT_RECIPE " +
				"--first -m --first gpt-5 --first fix it --home /codex/mine --terminal tmux " +
				"-- --no-daemon --dangerously-bypass-approvals-and-sandbox",
		},
		{
			name: "cx resume in its own Herdr pane", codex: true, choice: inPane, place: "HERDR_SOCKET_PATH=/h.sock",
			words: []string{"resume", "--last", "--remote", "ws://h:1"}, recipe: codexRecipe(spawn.BackendHerdr, "CODEX_HOME"),
			want: "crosschat new --bin {launcher} --directory {dir} --engine codex --env CODEX_HOME --env PFM_SEAT_RECIPE " +
				"--first resume --first --last --first --remote --first ws://h:1 --here --home {home}/.codex " +
				"-- --dangerously-bypass-approvals-and-sandbox",
			values: map[string]string{"CODEX_HOME": "{home}/.codex"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := typeIn(t, test.choice)
			for name, value := range test.env {
				rig.env[name] = value
			}
			if test.setup != nil {
				test.setup(t, rig)
			}
			run := rig.claude
			if test.codex {
				run = rig.codex
			}
			if code := run(test.words...); code != 0 || rig.stdout.Len()+rig.stderr.Len() != 0 ||
				len(rig.fake.Calls()) != 0 {
				t.Fatalf("typed %q = %d, printed %q, told %q, asked %v",
					test.words, code, rig.stdout.String(), rig.stderr.String(), rig.fake.Calls())
			}
			if got := rig.line(rig.ran); got != test.want {
				t.Errorf("typed %q became\n%s\nwant\n%s", test.words, got, test.want)
			}
			at := strings.ReplaceAll(test.place, "{tmux}", rig.runtime.Paths.TmuxDir)
			if countEnvironmentEntry(rig.environ, at) != 1 {
				t.Errorf("crosschat is not told %s", at)
			}
			recipe, values := rig.recipe(t)
			if want := "{home}/bin/bash"; !test.codex && values["CLAUDE_CODE_SHELL"] != want {
				t.Errorf("CLAUDE_CODE_SHELL travels as %q, want %q", values["CLAUDE_CODE_SHELL"], want)
			}
			if !reflect.DeepEqual(recipe, test.recipe) {
				t.Errorf("the launcher is handed %+v\nwant %+v", recipe, test.recipe)
			}
			for name, want := range test.values {
				if values[name] != want {
					t.Errorf("%s travels as %q, want %q", name, values[name], want)
				}
			}
			if slices.Contains(test.words, "--settings") {
				var settings struct{ OutputStyle string }
				payload := rig.ran[slices.Index(rig.ran, "--settings")+1]
				if err := json.Unmarshal([]byte(payload), &settings); err != nil || settings.OutputStyle != "mine" {
					t.Errorf("settings carry output style %q, %v; want the person's", settings.OutputStyle, err)
				}
			}
		})
	}
}

// A pane that cannot hold the typed chat, its own already or behind another, gets the chat in a tab of its own:
// the shell comes back at once, a new chat takes the space of the chat it was typed in, one that goes on keeps
// its own, and only cx goes to its tab. A start crosschat refuses is told.
func TestATypedChatWithoutItsPaneGetsATab(t *testing.T) {
	idleProcessClock(t)
	for _, test := range []struct {
		name    string
		codex   bool
		words   []string
		refuses bool
		want    map[string]any
		space   string // the recipe's
		stderr  string
	}{
		{name: "a new chat", words: []string{"hi"}, space: "zz", want: map[string]any{
			"engine": "claude", "first": []any{"hi"}, "space": "zz",
		}},
		{
			name: "a new chat under an id of their own", words: []string{"--session-id", typedSession}, space: "zz",
			want: map[string]any{"engine": "claude", "first": []any{"--session-id", typedSession}, "space": "zz"},
		},
		{name: "a stored chat", words: []string{"--resume", typedSession}, want: map[string]any{
			"engine": "claude", "first": []any{"--resume", typedSession}, "space": "yy",
		}},
		{name: "the last chat", words: []string{"--continue"}, want: map[string]any{
			"engine": "claude", "first": []any{"--continue"}, "space": "demo",
		}},
		{name: "cx", codex: true, words: []string{"fix it"}, space: "zz", want: map[string]any{
			"engine": "codex", "first": []any{"fix it"}, "space": "zz", "attach": true,
		}},
		{
			name: "refused", words: []string{"hi"}, space: "zz", refuses: true, stderr: "pfm internal launch: no room\n",
			want: map[string]any{"engine": "claude", "first": []any{"hi"}, "space": "zz"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := typeIn(t, &spawn.BackendChoice{
				Backend: spawn.BackendHerdr, HerdrSocket: "/h.sock", HerdrPane: "w1:p1", HerdrWorkspace: "w1",
				Places: func(context.Context) (*place.Fleet, error) {
					return &place.Fleet{Spaces: map[string]string{"elder": "zz", typedSession: "yy"}}, nil
				},
			})
			if test.refuses {
				rig.fake.Answer = func(chatrouter.FakeCall) chatrouter.FakeAnswer {
					return chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: no room", Failed: true}
				}
			}
			state := fleetdb.OpenSharedState(context.Background(), rig.runtime.Paths)
			err := state.PutSeat(context.Background(), fleetdb.Seat{
				SeatID: "seat-1", SessionID: "elder", Backend: spawn.BackendHerdr, State: "live",
				HerdrSocket: "/h.sock", HerdrPane: "w1:p1",
			})
			if closeErr := state.Close(); err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			run, wantCode := rig.claude, 0
			if test.codex {
				run = rig.codex
			}
			if test.refuses {
				wantCode = 1
			}
			code := run(test.words...)
			calls := rig.fake.Calls()
			if code != wantCode || rig.stderr.String() != test.stderr || rig.ran != nil || len(calls) != 1 ||
				calls[0].Tool != "new" {
				t.Fatalf("typed %q = %d, told %q, became %q, asked %+v; want one new and %d %q",
					test.words, code, rig.stderr.String(), rig.ran, calls, wantCode, test.stderr)
			}
			got := map[string]any{}
			if err := json.Unmarshal([]byte(calls[0].Args), &got); err != nil {
				t.Fatal(err)
			}
			envs, _ := got["env"].([]any)
			space := ""
			for _, entry := range envs {
				if raw, found := strings.CutPrefix(entry.(string), chatrouter.EnvSeatRecipe+"="); found {
					recipe, err := chatrouter.DecodeSeatRecipe(raw)
					if err != nil {
						t.Fatal(err)
					}
					space = recipe.Space
				}
			}
			for _, name := range []string{"args", "bin", "directory", "env", "home"} {
				delete(got, name)
			}
			test.want["json"], test.want["terminal"] = true, "herdr"
			if !reflect.DeepEqual(got, test.want) || space != test.space ||
				calls[0].Place != "HERDR_SOCKET_PATH=/h.sock" {
				t.Errorf("crosschat was asked %v in space %q at %s\nwant %v in %q",
					got, space, calls[0].Place, test.want, test.space)
			}
		})
	}
}

// What stops a typed launch is told and starts nothing.
func TestATypedChatIsRefusedAloud(t *testing.T) {
	idleProcessClock(t)
	t.Run("no crosschat", func(t *testing.T) {
		rig := typeIn(t, nil)
		if err := os.Remove(rig.crosschat); err != nil {
			t.Fatal(err)
		}
		code := rig.claude("hi")
		want := "pfm internal launch: crosschat is not usable at crosschat: stat crosschat: no such file or directory — " +
			"install it with `make -C pfm host-install` in the Professor clone\n"
		if got := rig.line([]string{rig.stderr.String()}); code != 1 || got != want || rig.ran != nil {
			t.Fatalf("typed = %d %q, became %q; want 1 %q", code, got, rig.ran, want)
		}
	})
	for _, codex := range []bool{false, true} {
		rig := typeIn(t, nil)
		dead := filepath.Join(rig.home, "dead.sock")
		rig.runtime.Config.Chat.Backend = spawn.BackendHerdr
		run, who, door := rig.claude, "launch", "hook.launch"
		for name, value := range map[string]string{
			"HERDR_ENV": "1", "HERDR_PANE_ID": "w6:p3", "HERDR_SOCKET_PATH": dead,
		} {
			rig.env[name] = value
			t.Setenv(name, value)
		}
		if codex {
			run, who, door = rig.codex, "codex-typed", "shim.cx"
		}
		code := run()
		want := "pfm internal " + who + ": host refused at " + door + ": herdr backend asked for, but no Herdr server " +
			"runs at " + dead + ": stat " + dead + ": no such file or directory\n"
		if code != 10 || rig.stderr.String() != want || rig.ran != nil || rig.stdout.Len() != 0 {
			t.Fatalf("typed with Herdr down = %d %q, became %q; want 10 %q", code, rig.stderr.String(), rig.ran, want)
		}
	}
}

// A chat typed in a workbench starts as its persona, unless the words say otherwise.
func TestLaunchWorkbench(t *testing.T) {
	const disabled = `{"prompt":"scribe.md","engines":["codex"],"effort":"xhigh"}`
	const refusal = "pfm internal launch: workbench {dir}/acme/docs/scribe does not enable claude: add \"claude\" to " +
		"\"engines\" in {dir}/acme/docs/scribe/.professor/workbench.json\n"
	for _, test := range []struct {
		name, manifest           string
		words                    []string
		outside                  bool
		primary                  string
		prompt, effort, model    string
		firstPrompt, firstEffort string // of the words'
		stderr                   string
		refused, passes          bool
	}{
		{name: "new", prompt: "scribe.md", effort: "xhigh", model: "sonnet"},
		{name: "resume", words: []string{"--resume", typedSession}, prompt: "scribe.md", effort: "xhigh", model: "sonnet"},
		{
			name: "explicit", words: []string{"--effort", "low", "--system-prompt-file", "/work/alt.md"},
			model: "sonnet", firstPrompt: "/work/alt.md", firstEffort: "low",
		},
		{
			name: "invalid", manifest: `{"prompt":""}`,
			stderr: "pfm internal launch: workbench persona not applied ({dir}/acme/docs/scribe/.professor/workbench.json: " +
				"\"prompt\" is required); launching without it\n",
		},
		{
			name: "unknown effort", manifest: `{"prompt":"scribe.md","effort":"turbo"}`, prompt: "scribe.md",
			stderr: "pfm internal launch: workbench {dir}/acme/docs/scribe: unknown Claude effort \"turbo\" " +
				"(want low, medium, high, xhigh or max); launching the persona on the default effort\n",
		},
		{name: "disabled", manifest: disabled, refused: true, stderr: refusal},
		// --session-id names a NEW session: a disabled engine is refused.
		{
			name: "disabled session id", manifest: disabled, words: []string{"--session-id", typedSession}, refused: true,
			stderr: refusal,
		},
		{name: "disabled resume", manifest: disabled, words: []string{"--continue"}},
		{name: "outside", outside: true},
		{name: "version", manifest: `{"prompt":""}`, words: []string{"--version"}, passes: true},
		{name: "mcp", manifest: `{"prompt":""}`, words: []string{"mcp", "list"}, passes: true},
		{
			name: "unreadable primary", primary: "garbage", prompt: "scribe.md", effort: "xhigh", model: "sonnet",
			stderr: "pfm: primary account unreadable (read primary account: parse primary account mirror: " +
				"strconv.Atoi: parsing \"garbage\": invalid syntax); launching on account 1\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := typeIn(t, nil)
			root, project := rig.dir, filepath.Join(rig.dir, "acme")
			rig.dir = filepath.Join(project, "docs", "scribe")
			if test.manifest == "" {
				test.manifest = `{"prompt":"scribe.md","effort":"xhigh","model":"sonnet"}`
			}
			files := map[string]string{
				filepath.Join(project, ".professor", "baseline.json"): "{}",
				paths.WorkbenchManifest(rig.dir):                      test.manifest,
				filepath.Join(rig.dir, ".professor", "scribe.md"):     "You are scribe.",
				filepath.Join(project, "src", "main.go"):              "",
			}
			if test.primary != "" {
				files[filepath.Join(rig.home, ".claude-primary")] = test.primary
			}
			for path, body := range files {
				if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.prompt != "" {
				test.prompt = filepath.Join(rig.dir, ".professor", test.prompt)
			}
			if test.outside {
				rig.dir = filepath.Join(project, "src")
			}
			code, wantCode := rig.claude(test.words...), 0
			if test.refused {
				wantCode = 1
			}
			if want := strings.ReplaceAll(test.stderr, "{dir}", root); code != wantCode || rig.stderr.String() != want {
				t.Fatalf("launch = %d %q, want %d %q", code, rig.stderr.String(), wantCode, want)
			}
			if test.refused {
				if rig.ran != nil {
					t.Fatalf("a refused launch became %q", rig.ran)
				}
				return
			}
			if test.passes {
				if want := append([]string{"/opt/claude"}, test.words...); !slices.Equal(rig.ran, want) {
					t.Fatalf("pass-through became %q, want %q", rig.ran, want)
				}
				return
			}
			fence := slices.Index(rig.ran, "--")
			// The model and the effort of pfm's part are crosschat's own flags.
			own := map[string]string{}
			var first []string
			for index, word := range rig.ran[:fence] {
				switch word {
				case "--first":
					first = append(first, rig.ran[index+1])
				case "--model", "--effort":
					if rig.ran[index-1] != "--first" {
						own[word] = rig.ran[index+1]
					}
				}
			}
			persona, err := claudelaunch.Parse(append([]string{"claude"}, rig.ran[fence+1:]...))
			if err != nil {
				t.Fatal(err)
			}
			typed, err := claudelaunch.Parse(append([]string{"claude"}, first...))
			if err != nil {
				t.Fatal(err)
			}
			got := []string{persona.PromptFile, own["--effort"], own["--model"], typed.PromptFile, typed.Effort}
			want := []string{test.prompt, test.effort, test.model, test.firstPrompt, test.firstEffort}
			if !slices.Equal(got, want) {
				t.Fatalf("persona = %q, want %q; ran %q", got, want, rig.line(rig.ran))
			}
		})
	}
}
