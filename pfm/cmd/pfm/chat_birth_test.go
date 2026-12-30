package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// birthMachine is a machine of two Claude accounts and one Codex account that starts its chats in tmux, with a
// project folder and the workbenches of newWorkbenchRunFixture.
type birthMachine struct {
	root, work, scribe, duo string
	host                    *deps.FakeRunner
}

func newBirthMachine(t *testing.T) birthMachine {
	t.Helper()
	root := jailTest(t)
	for name, value := range map[string]string{
		"TMUX": "", "TMUX_PANE": "", "HERDR_ENV": "", "HERDR_PANE_ID": "",
		"HERDR_SOCKET_PATH":      filepath.Join(root, "absent.sock"),
		"CLAUDE_CODE_SESSION_ID": "", "CODEX_THREAD_ID": "", "CHAT_SENDER_SESSION": "",
		spawn.TestFreshSocketEnv: "cc-birth",
	} {
		t.Setenv(name, value)
	}
	machine := birthMachine{root: root, work: filepath.Join(root, "project"), host: &deps.FakeRunner{}}
	machine.scribe, machine.duo = newWorkbenchRunFixture(t, root)
	codex := filepath.Join(root, "codex")
	config, err := json.Marshal(map[string]any{
		"version": 2,
		"accounts": []map[string]any{
			{"id": 1, "configDir": filepath.Join(root, "home", ".cc", "1")},
			{"id": 2, "configDir": filepath.Join(root, "home", ".cc", "2")},
		},
		"claude": map[string]any{"systemPrompt": "production"},
		"codex":  map[string]any{"homes": []map[string]any{{"id": 1, "home": codex}}},
		"chat":   map[string]any{"backend": "tmux"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		os.Getenv(paths.EnvConfig):                      string(config),
		filepath.Join(codex, "auth.json"):               `{"OPENAI_API_KEY":"k"}`,
		filepath.Join(root, "home", ".cc", "2", "keep"): "",
		filepath.Join(machine.work, "keep"):             "",
		filepath.Join(root, "alt.md"):                   "ALT PROMPT",
	} {
		if err := atomicfile.Write(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"claude", "codex", "omp"} {
		machine.host.ScriptLookPath(name, "/opt/"+name, nil)
	}
	previous := commandRunner
	commandRunner = machine.host
	t.Cleanup(func() { commandRunner = previous })
	return machine
}

// birthTold is a crosschat call as a birth's test reads it: its flags less pfm's launcher, then of the launch line
// (TestLaunch holds it whole) the cache mode and the system prompt.
func birthTold(t *testing.T, call chatrouter.FakeCall) string {
	t.Helper()
	args := map[string]any{}
	if err := json.Unmarshal([]byte(call.Args), &args); err != nil {
		t.Fatal(err)
	}
	extra := ""
	if env, launched := args["env"].([]any); launched {
		delete(args, "bin")
		delete(args, "env")
		for _, entry := range env {
			if cache, found := strings.CutPrefix(entry.(string), "CACHE_LIVE_CONTROL_MAIN_TTL="); found {
				extra += " cache=" + cache
			}
		}
		words, _ := args["args"].([]any)
		at := slices.Index(words, any("--"))
		if args["args"] = words[:at]; at == 0 {
			delete(args, "args")
		}
		for index, word := range words[at:] {
			if word == "--system-prompt-file" {
				extra += " prompt=" + words[at+index+1].(string)
			}
			if body, found := strings.CutPrefix(word.(string), "developer_instructions="); found {
				extra += " prompt=" + body
			}
		}
	}
	line, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return call.Tool + " " + string(line) + extra
}

// installOMP gives machine an omp account, which pfm knows by its agent directory.
func installOMP(t *testing.T, machine birthMachine) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(machine.root, "home", ".omp", "agent", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// `pfm chat new` hands crosschat the account, cache, prompt channel and waits its flags ask for, prints the summary
// of the chat it started and tells what its first turn came to.
func TestChatNewStartsAChatThroughCrosschat(t *testing.T) {
	const (
		summary = "cc\tw1\tcc-birth\tnamed\tlisted\nattach: tmux -L cc-birth attach -t cc-birth\n"
		plain   = `new {"directory":"{root}/project","engine":"claude","home":"{root}/home/.cc/1","json":true,"name":"w1",` +
			`"terminal":"tmux"} cache=1h`
		asking = `new {"args":["do it"],"directory":"{root}/project","engine":"claude","home":"{root}/home/.cc/1",` +
			`"json":true,"name":"w1","settle":"1","terminal":"tmux","wait":"10"} cache=1h`
	)
	for _, test := range []struct {
		name       string
		args       []string // after `chat new --engine cc --cwd {root}/project`
		breaks     func(t *testing.T, machine birthMachine)
		turn       map[string]any // what crosschat says beside the chat it started
		failed     *chatrouter.FakeAnswer
		told       string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "a name", args: []string{"--name", "w1"}, told: plain, wantStdout: summary},
		{name: "a name in place of a flag", args: []string{"w1"}, told: plain, wantStdout: summary},
		{
			name: "account, cache, model and effort",
			args: []string{"--name", "w1", "--account", "2", "--cache", "5m", "--model", "opus", "--effort", "high"},
			told: `new {"directory":"{root}/project","effort":"high","engine":"claude","home":"{root}/home/.cc/2",` +
				`"json":true,"model":"opus","name":"w1","terminal":"tmux"} cache=5m`,
			wantStdout: summary,
		},
		{
			name: "a killed name", args: []string{"--name", "🔴w1"},
			told:       strings.Replace(plain, `"w1"`, `"🔴w1"`, 1),
			wantStdout: "cc\t🔴w1\tcc-birth\tnamed\tlisted\nattach: tmux -L cc-birth attach -t cc-birth\n",
		},
		{
			name: "a prompt", args: []string{"--name", "w1", "do", "it"}, turn: map[string]any{"outcome": "timeout"},
			told: asking, wantStdout: summary,
		},
		{
			name: "a turn the model server refused", args: []string{"--name", "w1", "do it"},
			turn: map[string]any{"outcome": "turn_error", "error": "overloaded"},
			told: asking, wantCode: 8, wantStdout: summary,
			wantStderr: "pfm chat new: w1's first turn ended on an API error (overloaded) — the model server refused the " +
				"prompt; attach it and look: pfm chat open \"w1\"\n",
		},
		{
			name: "a trust question", args: []string{"--name", "w1", "do it"},
			turn: map[string]any{"outcome": "undelivered", "error": "folder trust"},
			told: asking, wantCode: 6, wantStdout: summary,
			wantStderr: "pfm chat new: w1 is alive, held at a question: folder trust; open it with `pfm chat open w1` and " +
				"answer it; pfm left it unanswered\n",
		},
		{
			name: "an awaited answer alone on stdout",
			args: []string{"--name", "w1", "--await", "--timeout", "30", "--settle", "4", "do it"},
			turn: map[string]any{"outcome": "answered", "answer": "pong"},
			told: `new {"args":["do it"],"directory":"{root}/project","engine":"claude","home":"{root}/home/.cc/1",` +
				`"json":true,"name":"w1","settle":"4","terminal":"tmux","wait":"30"} cache=1h`,
			wantStdout: "pong\n", wantStderr: summary,
		},
		{
			name: "attached", args: []string{"--name", "w1", "--attach"},
			told: `new {"attach":true,"directory":"{root}/project","engine":"claude","home":"{root}/home/.cc/1",` +
				`"json":true,"name":"w1","terminal":"tmux"} cache=1h`,
			turn:       map[string]any{"attach": []string{"tmux", "-S", "x", "attach"}},
			wantStdout: summary + "TMUX= tmux -L 'cc-birth' attach -t '%0'\n",
		},
		{
			name: "attached in a Herdr pane", args: []string{"--name", "w1", "--attach"},
			breaks: func(t *testing.T, _ birthMachine) {
				t.Setenv("HERDR_ENV", "1")
				t.Setenv("HERDR_PANE_ID", "w6:p3")
			},
			turn: map[string]any{"attach": []string{"tmux", "-S", "x", "attach"}},
			told: `new {"attach":true,"directory":"{root}/project","engine":"claude","home":"{root}/home/.cc/1",` +
				`"json":true,"name":"w1","terminal":"tmux"} cache=1h`,
			wantCode: 10, wantStdout: summary,
			wantStderr: "pfm chat new: attach: host refused at tmux attach: this terminal is Herdr pane w6:p3, where a " +
				"tmux client is never attached; open the chat from a plain terminal\n",
		},
		{
			name: "codex", args: []string{"--name", "w1", "--engine", "cx"},
			told: `new {"directory":"{root}/project","engine":"codex","home":"{root}/codex","json":true,"name":"w1",` +
				`"terminal":"tmux"}`,
			wantStdout: strings.Replace(summary, "cc\t", "cx\t", 1),
		},
		{
			name: "omp", breaks: installOMP,
			args: []string{"--name", "w1", "--engine", "omp", "--model", "lab/large", "--effort", "Max", "do it"},
			told: `new {"args":["do it"],"directory":"{root}/project","effort":"max","engine":"omp",` +
				`"home":"{root}/home/.omp/agent","json":true,"model":"lab/large","name":"w1","settle":"1",` +
				`"terminal":"tmux","wait":"10"}`,
			wantStdout: strings.Replace(summary, "cc\t", "om\t", 1),
		},
		{
			name: "a role for omp", breaks: installOMP, wantCode: 2,
			args: []string{"--name", "w1", "--engine", "om", "--agent-role", "reviewer"},
			wantStderr: "pfm chat new: --agent-role is not supported for omp: omp keeps its own context: " +
				"it takes no role, workbench persona or system prompt from Professor\n",
		},
		{
			name: "an effort omp has not", breaks: installOMP, wantCode: 2,
			args: []string{"--name", "w1", "--engine", "om", "--effort", "ultra"},
			wantStderr: "pfm chat new: unknown omp effort \"ultra\" (want off, minimal, low, medium, high, xhigh, max, " +
				"persistent, auto)\n",
		},
		{
			name: "a system prompt of its own", args: []string{"--name", "w1", "--harness-prompt", "{root}/alt.md"},
			told: plain + " prompt={root}/alt.md", wantStdout: summary,
		},
		{
			name: "refused by crosschat", args: []string{"--name", "w1"}, told: plain, wantCode: 1,
			failed:     &chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: new: tmux is gone", Failed: true},
			wantStderr: "pfm chat new: new: tmux is gone\n",
		},
		{
			name: "a cache of another length", args: []string{"--name", "w1", "--cache", "2h"}, wantCode: 2,
			wantStderr: "pfm chat new: --cache must be 1h or 5m\n",
		},
		{
			name: "a backend it does not know", args: []string{"--name", "w1", "--backend", "other"}, wantCode: 2,
			wantStderr: "pfm chat new: --backend must be auto, tmux or herdr\n",
		},
		{
			name: "Herdr asked for while none runs", args: []string{"--name", "w1", "--backend", "herdr"}, wantCode: 10,
			wantStderr: "pfm chat new: host refused at cli.new: herdr backend asked for, but no Herdr server runs at " +
				"{root}/absent.sock: stat {root}/absent.sock: no such file or directory\n",
		},
		{
			name: "an account outside the roster", args: []string{"--name", "w1", "--account", "9"}, wantCode: 2,
			wantStderr: "pfm chat new: requested Claude account 9 is not in the configured roster\n",
		},
		{
			name: "codex logged out", args: []string{"--name", "w1", "--engine", "cx"}, wantCode: 1,
			breaks: func(t *testing.T, machine birthMachine) {
				if err := os.Remove(filepath.Join(machine.root, "codex", "auth.json")); err != nil {
					t.Fatal(err)
				}
			},
			wantStderr: "pfm chat new: Codex account 1: {root}/codex/auth.json must contain tokens.access_token with " +
				"tokens.account_id, or OPENAI_API_KEY — run codex login\n",
		},
		{
			name: "an empty prompt file", args: []string{"--name", "w1", "--prompt-file", "{root}/project/keep"}, wantCode: 2,
			wantStderr: "pfm chat new: prompt file {root}/project/keep is empty\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine := newBirthMachine(t)
			if test.breaks != nil {
				test.breaks(t, machine)
			}
			told := ""
			serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				told += birthTold(t, call)
				if test.failed != nil {
					return *test.failed
				}
				return bornAnswer(machine, test.turn)
			})
			args := []string{"chat", "new", "--engine", "cc", "--cwd", machine.work}
			for _, arg := range test.args {
				args = append(args, strings.ReplaceAll(arg, "{root}", machine.root))
			}
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			gotOut, gotErr, gotTold := rooted(stdout.String(), machine.root), rooted(stderr.String(), machine.root),
				rooted(told, machine.root)
			if code != test.wantCode || gotOut != test.wantStdout || gotErr != test.wantStderr || gotTold != test.told {
				t.Fatalf("pfm %q = %d\nstdout %q\nstderr %q\ntold %q\nwant %d\nstdout %q\nstderr %q\ntold %q",
					args, code, gotOut, gotErr, gotTold, test.wantCode, test.wantStdout, test.wantStderr, test.told)
			}
		})
	}
}

// In the person's own plain Herdr pane `pfm chat new --attach` hands the pane to the start itself: nothing is asked
// of crosschat before, and a caller that is no terminal gets the line to run.
func TestChatNewAttachedInItsOwnHerdrPaneRunsThere(t *testing.T) {
	machine := newBirthMachine(t)
	serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		t.Errorf("crosschat was asked %s %s", call.Tool, call.Args)
		return bornAnswer(machine, nil)
	})
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	ctx := pfmchat.WithPlacement(t.Context(), spawn.BackendChoice{
		Backend: spawn.BackendHerdr, HerdrSocket: "/h.sock", HerdrPane: "w1:p1", HerdrWorkspace: "w1", InPlace: true,
	})
	var stdout, stderr bytes.Buffer
	code := runRun(ctx, []string{"--engine", "cc", "--cwd", machine.work, "--name", "w1", "--attach"},
		&stdout, &stderr, runtime, nil, nil)
	summary, line, _ := strings.Cut(rooted(stdout.String(), machine.root), "\n")
	const start = "'exec' 'env' '-C' '{root}/project' 'HERDR_SOCKET_PATH=/h.sock' "
	_, command, _ := strings.Cut(line, " 'new' ")
	command, _, _ = strings.Cut(command, " '--env' ")
	if code != 0 || stderr.Len() != 0 || summary != "cc\tw1\therdr\t/h.sock\tw1:p1\tstarting" ||
		!strings.HasPrefix(line, start) ||
		command != "'--bin' '{root}/home/.local/state/pfm/seat-engine' '--directory' '{root}/project' '--engine' 'claude'" {
		t.Fatalf("pfm chat new --attach in place = %d\nstdout %q\nstderr %q", code, stdout.String(), stderr.String())
	}
}

// bornAnswer is crosschat's started chat, in the tmux server pfm named for it.
func bornAnswer(machine birthMachine, turn map[string]any) chatrouter.FakeAnswer {
	row := map[string]any{
		"address": "w1", "chat_id": "c1",
		"terminal": "tmux:" + filepath.Join(machine.root, "tmux", "cc-birth") + ":%0",
	}
	for key, value := range turn {
		row[key] = value
	}
	return chatrouter.FakeAnswer{JSON: row}
}

// A chat born in a workbench takes its name, effort, engine and prompt from the manifest; an unusable manifest
// costs a warning, a launch no account can take is refused.
func TestChatNewInAWorkbench(t *testing.T) {
	newLine := func(dir, name, effort, prompt string) string {
		if effort != "" {
			effort = `"effort":"` + effort + `",`
		}
		if prompt != "" {
			prompt = " prompt=" + prompt
		}
		return `new {"directory":"{root}/work/acme/docs/` + dir + `",` + effort +
			`"engine":"claude","home":"{root}/home/.cc/1","json":true,"name":"` + name + `","terminal":"tmux"} cache=1h` + prompt
	}
	const scribePrompt = "{root}/work/acme/docs/scribe/.professor/scribe.md"
	for _, test := range []struct {
		name       string
		dir        string // under {root}/work/acme/docs, scribe when empty
		args       []string
		files      map[string]string // under {root}/work/acme/docs
		env        string            // the session variable of the calling chat's engine
		loggedOut  bool
		again      bool // a first launch took the pool's first name
		told       string
		wantCode   int
		wantStderr string
	}{
		{name: "a name of its own", args: []string{"--engine", "cc"}, told: newLine("scribe", "_SCRIBE.1", "xhigh", scribePrompt)},
		{
			name: "the next number", args: []string{"--engine", "cc"}, again: true,
			told: newLine("scribe", "_SCRIBE.2", "xhigh", scribePrompt),
		},
		{
			name: "an effort asked for", args: []string{"--engine", "cc", "--effort", "high"},
			told: newLine("scribe", "_SCRIBE.1", "high", scribePrompt),
		},
		{
			name: "a prompt asked for", args: []string{"--engine", "cc", "--harness-prompt", "{root}/alt.md"},
			told: newLine("scribe", "_SCRIBE.1", "xhigh", "{root}/alt.md"),
		},
		{
			name: "a role over it", args: []string{"--engine", "cc", "--agent-role", "r"},
			told: newLine("scribe", "_SCRIBE.1", "xhigh", "<!-- pfm agent-role: r -->\nYou are scribe.\n\n---\n\nROLE R"),
		},
		{
			name: "the calling chat's engine, which it enables", dir: "duo", env: "CLAUDE_CODE_SESSION_ID",
			told: newLine("duo", "DUO.1", "", "{root}/work/acme/docs/duo/.professor/duo.md"),
		},
		{
			name: "the calling chat's engine, which it does not", env: "CODEX_THREAD_ID",
			told: newLine("scribe", "_SCRIBE.1", "xhigh", scribePrompt),
		},
		{
			name: "no account for any engine", dir: "only", loggedOut: true, wantCode: 2,
			files: map[string]string{
				"only/.professor/workbench.json": `{"prompt":"p.md","engines":["opencode"]}`, "only/.professor/p.md": "P",
			},
			wantStderr: "pfm chat new: workbench {root}/work/acme/docs/only enables opencode, and this machine has no " +
				"account for any of them\n",
		},
		{
			name: "a manifest it cannot read", args: []string{"--engine", "cc", "--name", "x"},
			files: map[string]string{"scribe/.professor/workbench.json": `{"prompt":""}`},
			told:  newLine("scribe", "x", "", ""),
			wantStderr: "pfm chat new: workbench persona not applied ({root}/work/acme/docs/scribe/.professor/workbench.json: " +
				"\"prompt\" is required); launching without it\n",
		},
		{
			name: "an effort it cannot mean", args: []string{"--engine", "cc"},
			files: map[string]string{
				"scribe/.professor/workbench.json": `{"prompt":"scribe.md","title":"Scribe","name":"_SCRIBE","effort":"bogus"}`,
			},
			told: newLine("scribe", "_SCRIBE.1", "", scribePrompt),
			wantStderr: "pfm chat new: workbench {root}/work/acme/docs/scribe: unknown Claude effort \"bogus\" (want low, " +
				"medium, high, xhigh or max); launching the persona on the default effort\n",
		},
		{
			name: "codex", dir: "duo", args: []string{"--engine", "cx"},
			told: `new {"directory":"{root}/work/acme/docs/duo","engine":"codex","home":"{root}/codex","json":true,` +
				`"name":"DUO.1","terminal":"tmux"} prompt="""` + "\nYou are duo." + `"""`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine := newBirthMachine(t)
			docs := filepath.Dir(machine.scribe)
			for path, body := range test.files {
				if err := atomicfile.Write(filepath.Join(docs, path), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if test.env != "" {
				t.Setenv(test.env, "caller")
			}
			told := ""
			serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				told = birthTold(t, call)
				if at := strings.Index(
					told,
					" prompt=",
				); at >= 0 &&
					strings.Contains(told, "/sid/") { // a composed role
					body, err := os.ReadFile(told[at+len(" prompt="):])
					if err != nil {
						t.Error(err)
					}
					told = told[:at] + " prompt=" + string(body)
				}
				return bornAnswer(machine, nil)
			})
			dir := filepath.Join(docs, "scribe")
			if test.dir != "" {
				dir = filepath.Join(docs, test.dir)
			}
			args := []string{"chat", "new", "--cwd", dir}
			for _, arg := range test.args {
				args = append(args, strings.ReplaceAll(arg, "{root}", machine.root))
			}
			var stdout, stderr bytes.Buffer
			if test.again {
				if code := run(args, &stdout, &stderr); code != 0 {
					t.Fatalf("the first launch = %d, %q", code, stderr.String())
				}
			}
			code := run(args, &stdout, &stderr)
			gotErr, gotTold := rooted(stderr.String(), machine.root), rooted(told, machine.root)
			if code != test.wantCode || gotErr != test.wantStderr || gotTold != test.told {
				t.Fatalf("pfm %q = %d\nstderr %q\ntold %q\nwant %d\nstderr %q\ntold %q",
					args, code, gotErr, gotTold, test.wantCode, test.wantStderr, test.told)
			}
		})
	}
}

// A launch crosschat refuses gives back what it took: the pool's name and the seat's prompt files.
func TestChatNewReleasesWhatAFailedLaunchTook(t *testing.T) {
	machine := newBirthMachine(t)
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: new: boom", Failed: true}
	})
	var stdout, stderr bytes.Buffer
	args := []string{"chat", "new", "--engine", "cc", "--cwd", machine.scribe, "--agent-role", "r"}
	if code := run(
		args,
		&stdout,
		&stderr,
	); code != 1 || stderr.String() != "pfm chat new: new: boom\n" ||
		stdout.Len() != 0 {
		t.Fatalf(
			"pfm %q = %d, stdout %q, stderr %q; want 1 and crosschat's refusal",
			args,
			code,
			stdout.String(),
			stderr.String(),
		)
	}
	if left := dirNames(t, filepath.Join(machine.root, "sid")); !slices.Equal(left, []string{".name-claims"}) {
		t.Errorf("the failed launch left %q", left)
	}
	name, found, err := pfmchat.WorkbenchName(context.Background(), machine.scribe, &stderr, nil)
	if err != nil || !found || name != "_SCRIBE.1" {
		t.Fatalf("the next name = %q, %v, %v; want _SCRIBE.1 free again", name, found, err)
	}
}

// A launch warning is held for the reader before an attach covers it, and printed once.
func TestChatNewHoldsAWarningBeforeItAttaches(t *testing.T) {
	machine := newBirthMachine(t)
	if err := os.WriteFile(paths.WorkbenchManifest(machine.scribe), []byte(`{"prompt":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return bornAnswer(machine, map[string]any{"attach": []string{"tmux", "attach"}})
	})
	t.Cleanup(launchnotice.Replace(strings.NewReader("\n"), true))
	var stdout, stderr bytes.Buffer
	code := run(
		[]string{"chat", "new", "--engine", "cc", "--name", "x", "--attach", "--cwd", machine.scribe},
		&stdout,
		&stderr,
	)
	want := "pfm chat new: workbench persona not applied ({root}/work/acme/docs/scribe/.professor/workbench.json: " +
		"\"prompt\" is required); launching without it\n" + launchnotice.EnterPrompt + "\n"
	if got := rooted(stderr.String(), machine.root); code != 0 || got != want {
		t.Fatalf("code %d, stderr %q; want 0 and %q", code, got, want)
	}
}

// `pfm chat new --switch` starts the chat and shows it, saying only where it is.
func TestChatNewSwitchesToTheChatItStarted(t *testing.T) {
	machine := newBirthMachine(t)
	asked := serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		switch call.Tool {
		case "status":
			return chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "chat_id": "c1", "engine": "claude", "state": "idle",
			}}
		case "new":
			return bornAnswer(machine, nil)
		}
		return bornAnswer(machine, map[string]any{"attach": []string{"tmux", "attach"}})
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"chat", "new", "--switch", "--name", "w1", "--cwd", machine.work}, &stdout, &stderr)
	calls := asked()
	if want := "opened w1 detached\ttmux socket cc-birth; reach it with pfm chat open c1\n"; code != 0 ||
		stdout.String() != want || stderr.String() != "" {
		t.Fatalf("code %d, stdout %q, stderr %q; want 0, %q and silence", code, stdout.String(), stderr.String(), want)
	}
	if want := []string{`status {"args":["c1"],"json":true}`, `switch {"args":["c1"],"json":true}`}; len(calls) != 3 ||
		!slices.Equal(calls[1:], want) {
		t.Fatalf("crosschat was asked %q, want a new and %q", calls, want)
	}
}

// A fork stays on its parent's account and cache mode: its launch record's, else the account of its home. An
// account nothing names is asked for where the machine has two of them.
func TestChatBranchForksOnItsParentsAccount(t *testing.T) {
	const (
		id      = "a1000000-1111-4111-8111-111111111111"
		refusal = "pfm chat branch: the account of session " + id + " could not be resolved (no launch record, no live " +
			"seat naming it); pass --account N\n"
	)
	fork := func(account, name, cache string) []string {
		return []string{`branch {"chat":"` + id + `","directory":"{root}/project","home":"{root}/home/.cc/` + account +
			`","json":true,"name":"` + name + `","terminal":"tmux"} cache=` + cache}
	}
	for _, test := range []struct {
		name       string
		args       []string
		home       string // the parent's, as crosschat knows it
		recorded   *fleetdb.Launch
		failed     bool
		want       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name: "of its launch record", args: []string{"fork"}, home: "{root}/home/.cc/1",
			recorded: &fleetdb.Launch{Account: 2}, want: fork("2", "fork", "5m"),
			wantStdout: "Branched a1000000… as \"fork\" on opus into detached socket cc-birth — waiting in pfm ls; open later " +
				"with pfm chat open \"fork\".\n",
		},
		{
			name: "of its home", args: []string{"--name", "fork"}, home: "{root}/home/.cc/2", want: fork("2", "fork", "1h"),
			wantStdout: "Branched a1000000… as \"fork\" on opus into detached socket cc-birth — waiting in pfm ls; open later " +
				"with pfm chat open \"fork\".\n",
		},
		{
			name: "named by the caller", args: []string{"--account", "1"}, recorded: &fleetdb.Launch{Account: 2, Cache1H: true},
			want: fork("1", "a1000000-branch", "1h"),
			wantStdout: "Branched a1000000… as \"a1000000-branch\" on opus into detached socket cc-birth — waiting in pfm ls; " +
				"open later with pfm chat open \"a1000000-branch\".\n",
		},
		{name: "named by nothing", args: []string{"fork"}, wantCode: 1, wantStderr: refusal},
		{
			name: "refused by crosschat", args: []string{"fork"}, home: "{root}/home/.cc/1", failed: true,
			want: fork("1", "fork", "1h"), wantCode: 1, wantStderr: "pfm chat branch: branch: no turn yet\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			machine := newBirthMachine(t)
			conversation := filepath.Join(machine.root, "home", ".cc", "1", "projects", "-p", id+".jsonl")
			if err := atomicfile.Write(conversation, []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if test.recorded != nil {
				test.recorded.SessionID, test.recorded.Engine = id, "claude"
				if err := fleetdb.RecordLaunch(context.Background(), jailPaths(t), *test.recorded, 1); err != nil {
					t.Fatal(err)
				}
			}
			var branched []string
			serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				if call.Tool == "branch" {
					branched = append(branched, rooted(birthTold(t, call), machine.root))
					if test.failed {
						return chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: branch: no turn yet", Failed: true}
					}
					return bornAnswer(machine, nil)
				}
				return chatrouter.FakeAnswer{JSON: map[string]any{
					"chat_id": "c0", "session_id": id, "engine": "claude", "state": "idle", "model": "opus",
					"home": strings.ReplaceAll(test.home, "{root}", machine.root),
				}}
			})
			args := append([]string{
				"chat", "branch", "--engine", "claude", "--session-id", id, "--cwd", machine.work,
			}, test.args...)
			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr ||
				!slices.Equal(branched, test.want) {
				t.Fatalf("pfm %q = %d\nstdout %q\nstderr %q\nbranched %q\nwant %d\nstdout %q\nstderr %q\nbranched %q",
					args, code, stdout.String(), stderr.String(), branched,
					test.wantCode, test.wantStdout, test.wantStderr, test.want)
			}
		})
	}
}
