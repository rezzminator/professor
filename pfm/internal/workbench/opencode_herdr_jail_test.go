//go:build jail

package workbench

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const herdrPluginDriver = `import fs from "node:fs"
import assert from "node:assert/strict"
import {pathToFileURL} from "node:url"
const row = JSON.parse(fs.readFileSync(0, "utf8"))
for (const key of ["HERDR_ENV", "TMUX"]) delete process.env[key]
for (const [key, value] of Object.entries(row.env)) process.env[key] = value
const module = await import(pathToFileURL(row.plugin))
assert.deepEqual(Object.keys(module), ["PfmHerdr"])
const logs = []
const client = {
  app: {log: async (input) => { logs.push(input.body) }},
  session: {get: async ({path}) => ({data: (row.stored ?? []).find((info) => info.id === path.id)})},
}
const hooks = await module.PfmHerdr({client})
// The same reporter from another staged copy stays silent.
fs.copyFileSync(row.plugin, row.plugin + ".copy.mjs")
const copy = await import(pathToFileURL(row.plugin + ".copy.mjs"))
assert.deepEqual(await copy.PfmHerdr({client}), {})
if (hooks.event) {
  for (const event of row.events) {
    if (event.type === "test.prompt") {
      assert.equal(typeof hooks["chat.message"], "function", "actual prompt submit hook must be registered")
      await hooks["chat.message"](event.input, event.output)
    } else if (event.type === "test.model") await hooks["chat.params"](event.input)
    else if (event.type === "test.together") await Promise.all(event.events.map((each) => hooks.event({event: each})))
    else await hooks.event({event})
  }
}
process.stdout.write(JSON.stringify({hasEvent: Boolean(hooks.event), logs}))
`

type herdrPluginRun struct {
	HasEvent bool `json:"hasEvent"`
	Logs     []struct {
		Service string `json:"service"`
		Level   string `json:"level"`
		Message string `json:"message"`
	} `json:"logs"`
}

// herdrRecorderCall is one invocation of the fake pfm: its arguments and the
// JSON the plugin piped on stdin.
type herdrRecorderCall struct {
	Verb  string
	Stdin map[string]string
}

func runHerdrPlugin(
	t *testing.T,
	env map[string]string,
	events []map[string]any,
	binary string,
) (herdrPluginRun, []herdrRecorderCall) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("OpenCode plugin fixtures require node: %v", err)
	}
	dir := t.TempDir()
	record := filepath.Join(dir, "calls.log")
	if binary == "" {
		binary = filepath.Join(dir, "bin", "pfm")
		script := "#!/bin/sh\nprintf '%s|%s\\n' \"$*\" \"$(cat)\" >> '" + record + "'\n"
		if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := testjail.WriteExecutable(binary, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	plugin := filepath.Join(dir, "herdr.mjs")
	if err := StageOpenCodeHerdrPlugin(plugin, binary); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"plugin": plugin, "env": env, "events": events,
		"stored": []map[string]any{{"id": "ses_kept", "title": "Kept title"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The path has no entry named pfm: only the staged absolute path can find it.
	command := exec.Command(node, "--input-type=module", "-e", herdrPluginDriver)
	command.Env = []string{"PATH=" + filepath.Dir(node) + ":/usr/bin:/bin", "HOME=" + dir}
	command.Stdin = bytes.NewReader(payload)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		t.Fatalf("Node plugin driver: %v\n%s\n%s", err, output, stderr.String())
	}
	var run herdrPluginRun
	if err := json.Unmarshal(output, &run); err != nil {
		t.Fatalf("driver output %q: %v", output, err)
	}
	var calls []herdrRecorderCall
	raw, err := os.ReadFile(record)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		args, stdin, _ := strings.Cut(line, "|")
		const prefix = "internal herdr-state --engine opencode "
		if !strings.HasPrefix(args, prefix) {
			t.Fatalf("plugin ran %q, want %q…", args, prefix)
		}
		call := herdrRecorderCall{Verb: strings.TrimPrefix(args, prefix), Stdin: map[string]string{}}
		if err := json.Unmarshal([]byte(stdin), &call.Stdin); err != nil {
			t.Fatalf("plugin piped %q: %v", stdin, err)
		}
		calls = append(calls, call)
	}
	return run, calls
}

func sessionEvent(kind, session string) map[string]any {
	return map[string]any{"type": kind, "properties": map[string]any{"sessionID": session}}
}

func statusEvent(session, status string) map[string]any {
	return map[string]any{"type": "session.status", "properties": map[string]any{
		"sessionID": session, "status": map[string]any{"type": status},
	}}
}

func createdEvent(session, parent string) map[string]any {
	info := map[string]any{"id": session}
	if parent != "" {
		info["parentID"] = parent
	}
	return map[string]any{"type": "session.created", "properties": map[string]any{"info": info}}
}

func updatedEvent(session, parent, title string) map[string]any {
	info := map[string]any{"id": session, "title": title}
	if parent != "" {
		info["parentID"] = parent
	}
	return map[string]any{"type": "session.updated", "properties": map[string]any{"info": info}}
}

func askedEvent(kind, session string, extra map[string]any) map[string]any {
	properties := map[string]any{"sessionID": session}
	for key, value := range extra {
		properties[key] = value
	}
	return map[string]any{"type": kind, "properties": properties}
}

func TestOpenCodeHerdrPluginReportsTheRootSessionThroughThePfmEntry(t *testing.T) {
	events := []map[string]any{
		createdEvent("ses_root", ""),
		statusEvent("ses_root", "busy"),
		askedEvent(
			"permission.asked",
			"ses_root",
			map[string]any{"permission": "edit", "patterns": []string{"src/app.ts"}},
		),
		sessionEvent("permission.replied", "ses_root"),
		statusEvent("ses_root", "idle"),
		sessionEvent("session.idle", "ses_root"),
		createdEvent("ses_child", "ses_root"),
		statusEvent("ses_child", "busy"),
		askedEvent("permission.asked", "ses_child", map[string]any{"permission": "bash"}),
		sessionEvent("permission.replied", "ses_child"),
		statusEvent("ses_child", "idle"),
		askedEvent(
			"question.asked",
			"ses_root",
			map[string]any{"questions": []map[string]any{{"question": "Which branch?"}}},
		),
		sessionEvent("question.replied", "ses_root"),
		statusEvent("ses_root", "retry"),
		statusEvent("ses_other", "busy"),
		{"type": "session.updated", "properties": map[string]any{"info": map[string]any{"id": "ses_noise"}}},
	}
	want := []herdrRecorderCall{
		{"start", map[string]string{"session_id": "ses_root"}},
		{"working", map[string]string{"session_id": "ses_root"}},
		{"blocked", map[string]string{"session_id": "ses_root", "message": "permission: edit src/app.ts"}},
		{"working", map[string]string{"session_id": "ses_root"}},
		{"idle", map[string]string{"session_id": "ses_root"}},
		{"blocked", map[string]string{"session_id": "ses_root", "message": "Which branch?"}},
		{"working", map[string]string{"session_id": "ses_root"}},
		{"end", map[string]string{"session_id": "ses_root"}},
	}
	for name, env := range map[string]map[string]string{
		"inside Herdr":         {"HERDR_ENV": "1"},
		"inside the chat tmux": {"TMUX": "/tmp/tmux-1/default,1,0"},
		"both":                 {"HERDR_ENV": "1", "TMUX": "/tmp/tmux-1/default,1,0"},
	} {
		t.Run(name, func(t *testing.T) {
			run, calls := runHerdrPlugin(t, env, events, "")
			if !run.HasEvent {
				t.Fatalf("plugin registered no event hook %s", name)
			}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("pfm calls:\n got %+v\nwant %+v", calls, want)
			}
			if len(run.Logs) != 0 {
				t.Fatalf("healthy run logged %+v", run.Logs)
			}
		})
	}
}

func TestOpenCodeHerdrPluginEndsOnDisposeAndStartsAgain(t *testing.T) {
	run, calls := runHerdrPlugin(t, map[string]string{"HERDR_ENV": "1"}, []map[string]any{
		createdEvent("ses_a", ""),
		statusEvent("ses_a", "busy"),
		{"type": "server.instance.disposed", "properties": map[string]any{"directory": "/work"}},
		statusEvent("ses_a", "busy"),
	}, "")
	want := []herdrRecorderCall{
		{"start", map[string]string{"session_id": "ses_a"}},
		{"working", map[string]string{"session_id": "ses_a"}},
		{"end", map[string]string{"session_id": "ses_a"}},
		{"start", map[string]string{"session_id": "ses_a"}},
		{"working", map[string]string{"session_id": "ses_a"}},
		{"end", map[string]string{"session_id": "ses_a"}},
	}
	if !run.HasEvent || !reflect.DeepEqual(calls, want) {
		t.Fatalf("hasEvent=%t pfm calls:\n got %+v\nwant %+v", run.HasEvent, calls, want)
	}
}

// A status for a session whose parentage is unknown is ignored until its
// created event arrives: event order never makes a sub-session the main one.
func TestOpenCodeHerdrPluginIgnoresASessionWhoseParentageIsUnknown(t *testing.T) {
	run, calls := runHerdrPlugin(t, map[string]string{"HERDR_ENV": "1"}, []map[string]any{
		statusEvent("ses_child", "busy"),
		createdEvent("ses_child", "ses_root"),
		statusEvent("ses_child", "idle"),
		createdEvent("ses_root", ""),
		statusEvent("ses_root", "busy"),
	}, "")
	want := []herdrRecorderCall{
		{"start", map[string]string{"session_id": "ses_root"}},
		{"working", map[string]string{"session_id": "ses_root"}},
		{"end", map[string]string{"session_id": "ses_root"}},
	}
	if !run.HasEvent || !reflect.DeepEqual(calls, want) {
		t.Fatalf("hasEvent=%t pfm calls:\n got %+v\nwant %+v", run.HasEvent, calls, want)
	}
}

// OpenCode names a fresh session "New session - {ISO time}" (a sub-session
// "Child session - {ISO time}") until the user or the model renames it; only a
// real title of a main session reaches the Herdr label.
func TestOpenCodeHerdrPluginForwardsAMainSessionTitleChange(t *testing.T) {
	const placeholder = "New session - 2026-10-16T01:02:03.456Z"
	disposed := map[string]any{"type": "server.instance.disposed", "properties": map[string]any{"directory": "/work"}}
	// The model call OpenCode titles a chat with, and a session it kept from an earlier run.
	titling := map[string]any{"type": "test.model", "input": map[string]any{"sessionID": "ses_root", "agent": "title"}}
	answering := map[string]any{
		"type":  "test.model",
		"input": map[string]any{"sessionID": "ses_root", "agent": "build"},
	}
	engineTitle := func(session, text, replaces string) herdrRecorderCall {
		stdin := map[string]string{"session_id": session, "title": text, "title_source": "engine"}
		if replaces != "" {
			stdin["title_replaces"] = replaces
		}
		return herdrRecorderCall{"title", stdin}
	}
	working := func(session string) herdrRecorderCall {
		return herdrRecorderCall{"working", map[string]string{"session_id": session}}
	}
	prompted := herdrRecorderCall{
		"working", map[string]string{"session_id": "ses_root", "hook_event_name": "chat.message"},
	}
	prompt := map[string]any{"type": "test.prompt", "input": map[string]any{"sessionID": "ses_root"}}
	titlingOf := func(session string) map[string]any {
		return map[string]any{"type": "test.model", "input": map[string]any{"sessionID": session, "agent": "title"}}
	}
	title := func(session, text string) herdrRecorderCall {
		return herdrRecorderCall{"title", map[string]string{"session_id": session, "title": text}}
	}
	start := func(session string) herdrRecorderCall {
		return herdrRecorderCall{"start", map[string]string{"session_id": session}}
	}
	end := func(session string) herdrRecorderCall {
		return herdrRecorderCall{"end", map[string]string{"session_id": session}}
	}
	for _, scenario := range []struct {
		name   string
		events []map[string]any
		want   []herdrRecorderCall
	}{
		{
			name: "a renamed main session forwards once per change and never the placeholder",
			events: []map[string]any{
				createdEvent("ses_root", ""),
				updatedEvent("ses_root", "", placeholder),
				updatedEvent("ses_root", "", "Fix the login redirect"),
				updatedEvent("ses_root", "", "Fix the login redirect"),
				updatedEvent("ses_root", "", "Fix the login redirect loop"),
				updatedEvent("ses_root", "", "Child session - 2026-10-16T01:02:03.456Z"),
			},
			want: []herdrRecorderCall{
				start("ses_root"),
				title("ses_root", "Fix the login redirect"),
				title("ses_root", "Fix the login redirect loop"),
				end("ses_root"),
			},
		},
		{
			name: "a user title that only resembles the placeholder forwards",
			events: []map[string]any{
				createdEvent("ses_root", ""),
				updatedEvent("ses_root", "", "New session - notes"),
				updatedEvent("ses_root", "", "New session - 2026-10-16"),
			},
			want: []herdrRecorderCall{
				start("ses_root"),
				title("ses_root", "New session - notes"),
				title("ses_root", "New session - 2026-10-16"),
				end("ses_root"),
			},
		},
		{
			name: "a sub-session and a session of unknown parentage never forward",
			events: []map[string]any{
				createdEvent("ses_root", ""),
				createdEvent("ses_child", "ses_root"),
				updatedEvent("ses_child", "ses_root", "Explore the auth module"),
				updatedEvent("ses_stranger", "ses_root", "Never created"),
				updatedEvent("ses_unknown", "", "Never created either"),
				updatedEvent("ses_root", "", "Real work"),
			},
			want: []herdrRecorderCall{start("ses_root"), title("ses_root", "Real work"), end("ses_root")},
		},
		{
			name: "an empty title is no change",
			events: []map[string]any{
				createdEvent("ses_root", ""),
				updatedEvent("ses_root", "", ""),
				updatedEvent("ses_root", "", "Real work"),
			},
			want: []herdrRecorderCall{start("ses_root"), title("ses_root", "Real work"), end("ses_root")},
		},
		{
			name: "a title OpenCode wrote says so, and the user's next one does not",
			events: []map[string]any{
				createdEvent("ses_root", ""), answering, titling,
				updatedEvent("ses_root", "", placeholder),
				updatedEvent("ses_root", "", "Fix login"),
				updatedEvent("ses_root", "", "My login"),
			},
			want: []herdrRecorderCall{
				start("ses_root"), engineTitle("ses_root", "Fix login", ""), title("ses_root", "My login"), end("ses_root"),
			},
		},
		{
			name: "after a failed turn the next title is the user's",
			events: []map[string]any{
				createdEvent("ses_root", ""), titling, sessionEvent("session.error", "ses_root"),
				updatedEvent("ses_root", "", "My login"),
			},
			want: []herdrRecorderCall{start("ses_root"), title("ses_root", "My login"), end("ses_root")},
		},
		{
			name: "a title that stood before is no new one, and the window's next chat names it",
			events: []map[string]any{
				statusEvent("ses_kept", "busy"),
				updatedEvent("ses_kept", "", "Kept title"),
				createdEvent("ses_root", ""), titling,
				updatedEvent("ses_root", "", "Fix login"),
			},
			want: []herdrRecorderCall{
				start("ses_kept"),
				{"working", map[string]string{"session_id": "ses_kept"}},
				engineTitle("ses_kept", "Kept title", ""),
				start("ses_root"),
				engineTitle("ses_root", "Fix login", "Kept title"),
				end("ses_root"),
			},
		},
		{
			name: "a title is forwarded again once the pane was released and restarted",
			events: []map[string]any{
				createdEvent("ses_root", ""),
				updatedEvent("ses_root", "", "Real work"),
				disposed,
				statusEvent("ses_root", "busy"),
				updatedEvent("ses_root", "", "Real work"),
			},
			want: []herdrRecorderCall{
				start("ses_root"),
				title("ses_root", "Real work"),
				end("ses_root"),
				start("ses_root"),
				{"working", map[string]string{"session_id": "ses_root"}},
				engineTitle("ses_root", "Real work", ""),
				end("ses_root"),
			},
		},
		{
			name: "a second prompt before the title leaves it OpenCode's",
			events: []map[string]any{
				createdEvent("ses_root", ""), titling, prompt, updatedEvent("ses_root", "", "Fix login"),
			},
			want: []herdrRecorderCall{
				start("ses_root"), prompted, engineTitle("ses_root", "Fix login", ""), end("ses_root"),
			},
		},
		{
			name: "a prompt after a turn that ended untitled leaves the next title the user's",
			events: []map[string]any{
				createdEvent("ses_root", ""), titling, statusEvent("ses_root", "idle"), prompt,
				updatedEvent("ses_root", "", "My login"),
			},
			want: []herdrRecorderCall{
				start("ses_root"),
				{"idle", map[string]string{"session_id": "ses_root"}},
				prompted,
				title("ses_root", "My login"),
				end("ses_root"),
			},
		},
		{
			name:   "a resumed chat's rename, heard first, is the user's",
			events: []map[string]any{updatedEvent("ses_kept", "", "Kept title")},
			want:   []herdrRecorderCall{start("ses_kept"), title("ses_kept", "Kept title"), end("ses_kept")},
		},
		{
			name: "a released pane's last title is replaced by no later chat",
			events: []map[string]any{
				statusEvent("ses_kept", "busy"),
				createdEvent("ses_root", ""),
				disposed,
				createdEvent("ses_next", ""), titlingOf("ses_next"),
				updatedEvent("ses_next", "", "Fix login"),
			},
			want: []herdrRecorderCall{
				start("ses_kept"), working("ses_kept"), start("ses_root"), end("ses_root"),
				start("ses_next"), engineTitle("ses_next", "Fix login", ""), end("ses_next"),
			},
		},
		{
			name: "each of two titles at once replaces the chat shown before its own",
			events: []map[string]any{
				createdEvent("ses_a", ""), updatedEvent("ses_a", "", "A"),
				createdEvent("ses_b", ""), createdEvent("ses_c", ""), statusEvent("ses_a", "busy"),
				titlingOf("ses_b"), titlingOf("ses_c"),
				{"type": "test.together", "events": []map[string]any{
					updatedEvent("ses_b", "", "Fix b"), updatedEvent("ses_c", "", "Fix c"),
				}},
			},
			want: []herdrRecorderCall{
				start("ses_a"), title("ses_a", "A"), start("ses_b"), start("ses_c"), start("ses_a"), working("ses_a"),
				start("ses_b"), start("ses_c"),
				engineTitle("ses_b", "Fix b", "A"), engineTitle("ses_c", "Fix c", "Fix b"),
				end("ses_c"),
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			run, calls := runHerdrPlugin(t, map[string]string{"HERDR_ENV": "1"}, scenario.events, "")
			if !run.HasEvent || !reflect.DeepEqual(calls, scenario.want) {
				t.Fatalf("hasEvent=%t pfm calls:\n got %+v\nwant %+v", run.HasEvent, calls, scenario.want)
			}
		})
	}
}

func TestOpenCodeHerdrPluginIsInertOutsideHerdrAndTmux(t *testing.T) {
	run, calls := runHerdrPlugin(t, map[string]string{}, []map[string]any{statusEvent("ses_a", "busy")}, "")
	if got := fmt.Sprintf("hasEvent %t calls %+v", run.HasEvent, calls); got != "hasEvent false calls []" {
		t.Fatalf("hasEvent=%t, pfm calls=%+v; want an empty plugin that spawns nothing", run.HasEvent, calls)
	}
}

func TestOpenCodeHerdrPluginSaysSoWhenThePfmBinaryCannotRun(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no", "pfm")
	run, calls := runHerdrPlugin(t, map[string]string{"HERDR_ENV": "1"}, []map[string]any{
		createdEvent("ses_a", ""),
		statusEvent("ses_a", "busy"),
	}, missing)
	if got, want := strings.ReplaceAll(
		fmt.Sprintf("calls %+v logs %+v", calls, run.Logs),
		missing,
		"{missing}",
	), "calls [] logs [{Service:pfm-herdr Level:error Message:spawn {missing} start: spawn {missing} ENOENT} {Service:pfm-herdr Level:error Message:spawn {missing} working: spawn {missing} ENOENT}]"; got != want {
		t.Fatalf("calls and logs = %q, want %q", got, want)
	}
}

func TestOpenCodeHerdrPluginReportsActualPromptWithoutPromptText(t *testing.T) {
	prompt := func(session string) map[string]any {
		return map[string]any{
			"type":  "test.prompt",
			"input": map[string]any{"sessionID": session},
			"output": map[string]any{
				"message": map[string]any{"role": "user"},
				"parts":   []map[string]any{{"type": "text", "text": "private prompt must not escape"}},
			},
		}
	}
	for name, env := range map[string]map[string]string{
		"native": {"HERDR_ENV": "1"},
		"tmux":   {"TMUX": "/jail/tmux,1,0"},
	} {
		t.Run(name, func(t *testing.T) {
			run, calls := runHerdrPlugin(t, env, []map[string]any{
				createdEvent("ses_root", ""),
				createdEvent("ses_child", "ses_root"),
				statusEvent("ses_root", "busy"),
				prompt("ses_root"), prompt("ses_root"),
				prompt("ses_child"), prompt("ses_unknown"), prompt(""),
				statusEvent("ses_root", "busy"),
			}, "")
			want := []herdrRecorderCall{
				{"start", map[string]string{"session_id": "ses_root"}},
				{"working", map[string]string{"session_id": "ses_root"}},
				{"working", map[string]string{"session_id": "ses_root", "hook_event_name": "chat.message"}},
				{"working", map[string]string{"session_id": "ses_root", "hook_event_name": "chat.message"}},
				{"working", map[string]string{"session_id": "ses_root"}},
				{"end", map[string]string{"session_id": "ses_root"}},
			}
			if !run.HasEvent || !reflect.DeepEqual(calls, want) || len(run.Logs) != 0 {
				t.Fatalf(
					"actual prompt reports must be distinct, private and main-session-only: calls=%+v want=%+v logs=%+v",
					calls,
					want,
					run.Logs,
				)
			}
		})
	}
}

// engineGuardPluginDriver loads the staged engine-guard plugin and runs its
// tool.execute.before over each call, printing each outcome, the warnings it
// logged and whether OpenCode's event loop ran while the guard did.
const engineGuardPluginDriver = `import fs from "node:fs"
import {pathToFileURL} from "node:url"
const row = JSON.parse(fs.readFileSync(0, "utf8"))
const logs = []
const mod = await import(pathToFileURL(row.plugin).href)
const hooks = await mod.PfmEngineGuard({directory: row.directory, client: {app: {log: async ({body}) => { logs.push(body.level + " " + body.message.split("\n")[0]) }}}})
const outcomes = []
let ticks = 0
let spinning = true
const spin = () => { ticks++; if (spinning) setImmediate(spin) }
setImmediate(spin)
for (const call of row.calls) {
  try {
    await hooks["tool.execute.before"]({tool: call.tool, sessionID: "s", callID: "c"}, {args: call.args})
    outcomes.push("allow")
  } catch (error) {
    outcomes.push("deny " + error.message)
  }
}
spinning = false
process.stdout.write(JSON.stringify({outcomes, logs, loopRan: ticks > 0}))
`

// TestOpenCodeEngineGuardPlugin runs the staged plugin under node against a
// recording pfm: a shell call reaches the guard as the hook payload, a deny
// throws its reason, no other tool spawns it, and a guard that fails lets
// the call through with one warning; the guard never blocks
// OpenCode's event loop. The plugin-log-dir plugin loads beside it, as in every
// chat: the process the guard starts, like an MCP server OpenCode starts, gets
// the staged folder as PLUGIN_LOG_DIR unless the chat started with a value.
func TestOpenCodeEngineGuardPlugin(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatalf("OpenCode plugin fixtures require node: %v", err)
	}
	for _, test := range []struct {
		name, wantLogDir string
		env              []string
	}{
		{"no log dir", "/host logs", nil},
		{"empty log dir", "/host logs", []string{"PLUGIN_LOG_DIR="}},
		{"the user's log dir", "/own", []string{"PLUGIN_LOG_DIR=/own"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			record := filepath.Join(dir, "calls.log")
			binary := filepath.Join(dir, "bin", "pfm")
			script := "#!/bin/sh\npayload=$(cat)\nprintf '%s|%s|%s\\n' \"$PLUGIN_LOG_DIR\" \"$*\" \"$payload\" >> '" + record + "'\n" +
				"case $payload in *deny-me*) printf '%s\\n' " +
				`'{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no git writes"}}'` +
				" ;; *crash*) echo broken >&2; exit 3 ;; esac\n"
			if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := testjail.WriteExecutable(binary, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			plugin := filepath.Join(dir, "guard.mjs")
			if err := StageOpenCodeEngineGuardPlugin(plugin, binary); err != nil {
				t.Fatal(err)
			}
			logDir := filepath.Join(dir, "log-dir.mjs")
			if err := StageOpenCodePluginLogDirPlugin(logDir, "/host logs"); err != nil {
				t.Fatal(err)
			}
			payload, err := json.Marshal(
				map[string]any{"plugin": plugin, "directory": "/proj", "calls": []map[string]any{
					{"tool": "bash", "args": map[string]any{"command": "ls", "workdir": "src"}},
					{"tool": "bash", "args": map[string]any{"command": "deny-me"}},
					{"tool": "write", "args": map[string]any{"filePath": "/proj/deny-me"}},
					{"tool": "apply_patch", "args": map[string]any{"patchText": "deny-me"}},
					{"tool": "bash", "args": map[string]any{"command": "crash"}},
				}},
			)
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(
				node,
				"--input-type=module",
				"-e",
				"for (const plugin of Object.values(await import(process.argv[1]))) await plugin({})\n"+engineGuardPluginDriver,
				logDir,
			)
			command.Env = append([]string{"PATH=" + filepath.Dir(node) + ":/usr/bin:/bin", "HOME=" + dir}, test.env...)
			command.Stdin = bytes.NewReader(payload)
			var stderr bytes.Buffer
			command.Stderr = &stderr
			output, err := command.Output()
			if err != nil {
				t.Fatalf("Node plugin driver: %v\n%s\n%s", err, output, stderr.String())
			}
			var run struct {
				Outcomes []string `json:"outcomes"`
				Logs     []string `json:"logs"`
				LoopRan  bool     `json:"loopRan"`
			}
			if err := json.Unmarshal(output, &run); err != nil {
				t.Fatalf("driver output %q: %v", output, err)
			}
			wantOutcomes := []string{"allow", "deny no git writes", "allow", "allow", "allow"}
			wantLogs := []string{"warn engine guard did not run (fail-open): broken"}
			if !reflect.DeepEqual(run.Outcomes, wantOutcomes) || !reflect.DeepEqual(run.Logs, wantLogs) ||
				!run.LoopRan {
				t.Fatalf("outcomes=%q logs=%q loopRan=%v, want %q and %q and true",
					run.Outcomes, run.Logs, run.LoopRan, wantOutcomes, wantLogs)
			}
			raw, err := os.ReadFile(record)
			if err != nil {
				t.Fatalf("read %s: %v", record, err)
			}
			wantCalls := test.wantLogDir + "|internal engine-guard --engine opencode|" +
				`{"tool_name":"bash","tool_input":{"command":"ls","workdir":"src"},"cwd":"/proj"}` + "\n" +
				test.wantLogDir + "|internal engine-guard --engine opencode|" +
				`{"tool_name":"bash","tool_input":{"command":"deny-me"},"cwd":"/proj"}` + "\n" +
				test.wantLogDir + "|internal engine-guard --engine opencode|" +
				`{"tool_name":"bash","tool_input":{"command":"crash"},"cwd":"/proj"}` + "\n"
			if string(raw) != wantCalls {
				t.Fatalf("guard calls in %s=\n%s\nwant\n%s", record, raw, wantCalls)
			}
		})
	}
}
