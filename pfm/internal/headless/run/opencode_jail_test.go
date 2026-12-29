//go:build jail

package run

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func opencodeValidEvents() string {
	return strings.Join([]string{
		`printf '%s\n' '{"type":"text","part":{"text":"answer","time":{"end":1}}}'`,
		`printf '%s\n' '{"type":"tool_use","part":{"tool":"StructuredOutput","state":{"status":"completed","input":{"answer":"answer"}}}}'`,
		`printf '%s\n' '{"type":"step_finish","part":{"reason":"stop","cost":0.125,"tokens":{"input":4,"output":2,"reasoning":1,"cache":{"read":3,"write":5}}}}'`,
	}, "\n")
}

// The child imports the exact generated plugin module through Node and runs it
// against host-shaped fixtures. This exercises the module itself; the separate
// missing-handshake test below keeps the process boundary fail-closed. The
// assertions are deliberately in the child because OpenCode's system transform
// contract requires mutating the array supplied by the host; replacing
// output.system can look equivalent in a shallow Go assertion while the host
// retains the original array.
func writeOpenCodeStub(t *testing.T, runBody string) string {
	t.Helper()
	return writeEngineStub(t, `if [ "${1:-}" = "serve" ]; then
  node --input-type=module - "$@" <<'NODE'
import fs from "node:fs"
import http from "node:http"

const args = process.argv.slice(2)
const portIndex = args.indexOf("--port")
const port = portIndex < 0 ? 0 : Number(args[portIndex + 1])
if (!Number.isInteger(port) || port < 0) throw new Error("fake OpenCode server did not receive a port")
let initialized = false
const assistantGets = new Map()
const server = http.createServer(async (request, response) => {
  const url = new URL(request.url ?? "/", "http://127.0.0.1")
  if (process.env.CAPTURE_DIR) fs.appendFileSync(process.env.CAPTURE_DIR + "/requests", request.method + " " + url.pathname + "\n")
  try {
    if (request.method === "GET" && url.pathname === "/global/health") {
      response.setHeader("content-type", "application/json")
      response.end(JSON.stringify({healthy: true}))
      return
    }
    if (request.method === "GET" && url.pathname === "/experimental/tool/ids") {
      if (process.env.CAPTURE_DIR) fs.appendFileSync(process.env.CAPTURE_DIR + "/catalog", "GET\n")
      if (!initialized && process.env.PFM_TEST_SERVER_LOAD_PLUGIN !== "0") {
        const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
        const module = await import(config.plugin[0])
        const hooks = await module.default({})
        if (typeof hooks.config !== "function") throw new Error("missing config hook")
        hooks.config({mcp: {inherited: {type: "remote"}}})
        initialized = true
      }
      response.setHeader("content-type", "application/json")
      response.end(JSON.stringify(["bash", "read", "server_tool", "remote_extra"]))
      return
    }
    if (request.method === "POST" && url.pathname === "/session") {
      response.setHeader("content-type", "application/json")
      response.end(JSON.stringify({id: "seed"}))
      return
    }
    if (request.method === "POST" && url.pathname === "/session/seed/message") {
      let body = ""
      for await (const chunk of request) body += chunk
      const payload = JSON.parse(body)
      if (payload.format?.type === "json_schema" && process.env.PFM_TEST_SERVER_LOAD_PLUGIN !== "0") {
        const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
        const module = await import(config.plugin[0])
        const hooks = await module.default({})
        const output = {message: {id: "seed-message", format: payload.format, tools: {}}}
        await hooks["chat.message"]({sessionID: "seed"}, output)
      }
      response.setHeader("content-type", "application/json")
      response.end(JSON.stringify({id: "seed-message"}))
      return
    }
    if (request.method === "DELETE" && url.pathname === "/session/seed") {
      response.statusCode = 204
      response.end()
      return
    }
    if (request.method === "GET" && url.pathname.startsWith("/session/") && url.pathname.endsWith("/message")) {
      // Persisted user messages can carry an Effect Schema class that loses
      // its prototype on hydration. The production collector must use the
      // assistant IDs recorded by the plugin event hook and avoid this bulk
      // endpoint entirely.
      response.statusCode = 400
      response.end("bulk history is not a valid result endpoint")
      return
    }
    if (request.method === "GET" && url.pathname.startsWith("/session/") && (url.pathname.endsWith("/message/assistant-1") || url.pathname.endsWith("/message/assistant-2"))) {
      const second = url.pathname.endsWith("/message/assistant-2")
      const two = process.env.PFM_TEST_TWO_ASSISTANTS === "1"
      const getCount = (assistantGets.get(url.pathname) ?? 0) + 1
      assistantGets.set(url.pathname, getCount)
      if (process.env.CAPTURE_DIR) fs.appendFileSync(process.env.CAPTURE_DIR + "/assistant-gets", url.pathname + "\n")
      const completed = !process.env.PFM_OPENCODE_SCHEMA_FILE || getCount > 1
      if (!completed) {
        response.setHeader("content-type", "application/json")
        response.end(JSON.stringify({info: {role: "assistant", parentID: "user", finish: "tool-calls", time: {}}, parts: [
          {type: "tool", tool: "StructuredOutput", state: {status: "completed", input: {answer: "answer"}}},
        ]}))
        return
      }
      response.setHeader("content-type", "application/json")
      if (two && !second) {
        response.end(JSON.stringify({info: {role: "assistant", parentID: "user", finish: "tool-calls", time: completed ? {completed: 1} : {}}, parts: [
          {type: "text", text: "intermediate", time: {end: 1}},
          {type: "tool", tool: "bash", state: {status: "completed", input: {command: "true"}}},
          {type: "step-finish", reason: "tool-calls", cost: 0.125, tokens: {input: 4, output: 2, reasoning: 1, cache: {read: 3, write: 5}}},
        ]}))
      } else if (two && second) {
        response.end(JSON.stringify({info: {role: "assistant", parentID: "user", finish: "stop", structured: {answer: "second"}, time: completed ? {completed: 2} : {}}, parts: [
          {type: "text", text: "final", time: {end: 2}},
          {type: "tool", tool: "StructuredOutput", state: {status: "completed", input: {answer: "second"}}},
          {type: "step-finish", reason: "stop", cost: 0.25, tokens: {input: 6, output: 3, reasoning: 2, cache: {read: 7, write: 9}}},
        ]}))
      } else {
        response.end(JSON.stringify({info: {role: "assistant", parentID: "user", finish: process.env.PFM_OPENCODE_SCHEMA_FILE ? "tool-calls" : "stop", structured: {answer: "answer"}, time: completed ? {completed: 1} : {}}, parts: [
          {type: "text", text: "answer", time: {end: 1}},
          {type: "tool", tool: "StructuredOutput", state: {status: "completed", input: {answer: "answer"}}},
          {type: "step-finish", reason: "stop", cost: 0.125, tokens: {input: 4, output: 2, reasoning: 1, cache: {read: 3, write: 5}}},
        ]}))
      }
      return
    }
    response.statusCode = 404
    response.end("not found")
  } catch (error) {
    console.error(String(error))
    response.statusCode = 500
    response.end("plugin initialization failed")
  }
})
server.listen(port, "127.0.0.1", () => console.log("opencode server listening on http://127.0.0.1:" + server.address().port))
NODE
  exit 0
fi
if [ "${1:-}" = "run" ]; then
`+runBody+`
  if [ "${PFM_TEST_SERVER_LOAD_PLUGIN:-1}" != "0" ] && [ -n "${PFM_OPENCODE_ASSISTANTS_FILE:-}" ]; then
    emit_assistant() {
    node --input-type=module <<'NODE'
import fs from "node:fs"
const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
const module = await import(config.plugin[0])
const hooks = await module.default({})
if (typeof hooks.event !== "function") throw new Error("missing event hook")
if (typeof hooks["chat.message"] !== "function") throw new Error("missing chat.message hook")
if (process.env.PFM_OPENCODE_SCHEMA_FILE) await hooks["chat.message"]({sessionID: "seed"}, {message: {id: "seed", format: {type: "json_schema", schema: {type: "object"}, retryCount: 2}, tools: {}}})
await hooks["chat.message"]({sessionID: "run"}, {message: {id: "user", format: {type: "text"}, tools: {}}})
await hooks.event({event: {type: "message.updated", properties: {
  info: {sessionID: "run", role: "assistant", parentID: "user", id: "assistant-1"}
}}})
if (process.env.PFM_TEST_TWO_ASSISTANTS === "1") await hooks.event({event: {type: "message.updated", properties: {
  info: {sessionID: "run", role: "assistant", parentID: "user", id: "assistant-2"}
}}})
if (process.env.CAPTURE_DIR) fs.writeFileSync(process.env.CAPTURE_DIR + "/native-complete", "done\n")
NODE
    }
	if [ -n "${PFM_TEST_DEFER_ASSISTANT:-}" ]; then
      (read -r _ < "$PFM_TEST_DEFER_ASSISTANT"; emit_assistant) > /dev/null 2>&1 &
    else
      emit_assistant
    fi
  fi
  if [ -n "${PFM_OPENCODE_MESSAGE_FILE:-}" ] && [ ! -f "$PFM_OPENCODE_MESSAGE_FILE" ]; then
    printf '%s\n' '{"sessionID":"run","messageID":"user"}' > "$PFM_OPENCODE_MESSAGE_FILE"
  fi
  exit 0
fi
echo "unexpected fake OpenCode invocation: $*" >&2
exit 2`)
}

// openCodeRequest is a run of a stub OpenCode under the test's own account home and scratch.
func openCodeRequest(t *testing.T, binary string, environment []string) Request {
	t.Helper()
	return Request{
		Config: opencodeMachine(binary, opencodeHome(t)), Engine: pfmengine.OpenCode,
		TempDir: t.TempDir(), Prompt: "hello", Env: environment,
	}
}

func TestRunOpenCodeFailsClosedWhenPluginDoesNotLoad(t *testing.T) {
	headlessJail(t)
	request := openCodeRequest(
		t,
		writeOpenCodeStub(t, opencodeValidEvents()),
		testEnv(t.TempDir(), "PFM_TEST_SERVER_LOAD_PLUGIN=0"),
	)
	request.Timeout = 5 * time.Second
	result, err := Run(context.Background(), request)
	equal(t, "error", errText(err), "OpenCode headless required plugin did not load")
	equal(t, "error state", result.IsError, true)
}

func TestRunOpenCodeNativeUsesNodePluginAndPreservesOutput(t *testing.T) {
	headlessJail(t)
	binary := writeOpenCodeStub(t, `node --input-type=module <<'NODE'
const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
const module = await import(config.plugin[0])
const hooks = await module.default({})
hooks.config({})
NODE
printf 'native OpenCode stream\n'`)
	var stdout bytes.Buffer
	request := openCodeRequest(t, binary, testEnv(t.TempDir()))
	request.Native, request.Stdout = true, &stdout
	result := mustRun(t, request)
	equal(t, "answer", result.Answer, "native OpenCode stream\n")
	equal(t, "stdout", stdout.String(), result.Answer)
}

func TestRunOpenCodeNativeWaitsForPersistedCompletion(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	// The deferred assistant event is emitted once the test releases it, which
	// it does once pfm's marker wait has looked and found no marker.
	deferred := filepath.Join(capture, "defer-assistant")
	must(t, syscall.Mkfifo(deferred, 0o600))
	stdout := &observedWriter{first: make(chan struct{})}
	request := openCodeRequest(t, writeOpenCodeStub(t, `printf 'native OpenCode stream\n'`),
		testEnv(capture, "PFM_TEST_DEFER_ASSISTANT="+deferred))
	request.Native, request.Timeout, request.Stdout = true, 10*time.Second, stdout
	looked := make(chan error, 1)
	previous := openCodeMarkerLooked
	openCodeMarkerLooked = func(markerErr error) {
		select {
		case looked <- markerErr:
		default:
		}
	}
	t.Cleanup(func() { openCodeMarkerLooked = previous })
	done := make(chan struct{})
	var result Result
	var err error
	go func() {
		result, err = Run(context.Background(), request)
		close(done)
	}()
	firstLook, _ := testwait.Receive(t, "pfm's first look for the assistant marker", looked)
	if !errors.Is(firstLook, os.ErrNotExist) {
		t.Fatalf("first marker look = %v, want %v before the assistant is released", firstLook, os.ErrNotExist)
	}
	must(t, os.WriteFile(deferred, []byte("go\n"), 0o600))
	testwait.Receive(t, "native OpenCode Run() to return once the assistant completed", done)
	must(t, err)
	if _, err := os.Stat(filepath.Join(capture, "native-complete")); err != nil {
		t.Fatalf("native OpenCode returned before persisted assistant completion: %v", err)
	}
	equal(t, "answer", result.Answer, "native OpenCode stream\n")
	equal(t, "stdout", stdout.String(), result.Answer)
}

func TestRunOpenCodeTimeoutKillsProcessGroup(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	binary := writeOpenCodeStub(t, `(`+testwait.Hold+` >/dev/null) &
echo "$!" > "$CAPTURE_DIR/child-pid"
`+testwait.Hold)
	killsProcessGroup(t, openCodeRequest(t, binary, testEnv(capture)), filepath.Join(capture, "child-pid"))
}

func TestRunOpenCodePersistenceUsesConfiguredDataHome(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	binary := writeOpenCodeStub(t, `printf '%s\n' "$XDG_DATA_HOME" > "$CAPTURE_DIR/data-home"
printf '%s\n' 'pfm-opencode-plugin-ready' > "$PFM_OPENCODE_PLUGIN_READY"
`+opencodeValidEvents())
	request := openCodeRequest(t, binary, testEnv(capture))
	result := mustRun(t, request)
	equal(t, "answer", result.Answer, "answer")
	equal(t, "persistent XDG_DATA_HOME", captured(t, filepath.Join(capture, "data-home")),
		filepath.Dir(request.Config.OpenCodeAccounts[0].Home))
}

func TestRunOpenCodeSealedOwnsScratchAndClearsInheritedControls(t *testing.T) {
	headlessJail(t)
	base, capture, requestedCWD := t.TempDir(), t.TempDir(), t.TempDir()
	binary := writeOpenCodeStub(t, `pwd > "$CAPTURE_DIR/pwd"
printf '%s\n' "$XDG_DATA_HOME" > "$CAPTURE_DIR/data-home"
printf '%s\n' "$XDG_CONFIG_HOME" > "$CAPTURE_DIR/config-home"
printf '%s\n' "$OPENCODE_DISABLE_PROJECT_CONFIG" > "$CAPTURE_DIR/disable-project"
printf '%s\n' "$PFM_OPENCODE_STRICT_MCP" > "$CAPTURE_DIR/strict-mcp"
printf '%s\n' 'pfm-opencode-plugin-ready' > "$PFM_OPENCODE_PLUGIN_READY"
`+opencodeValidEvents())
	request := openCodeRequest(
		t,
		binary,
		testEnv(capture, "OPENCODE_CONFIG=ambient-config", "OPENCODE_CONFIG_DIR=ambient-dir"),
	)
	request.CWD, request.TempDir, request.Sealed = requestedCWD, base, true
	request.SystemPrompt = stringPtr("sealed replacement")
	result := mustRun(t, request)
	equal(t, "answer", result.Answer, "answer")
	read := func(name string) string { return captured(t, filepath.Join(capture, name)) }
	if filepath.Clean(read("pwd")) == filepath.Clean(requestedCWD) {
		t.Errorf("sealed run used the requested cwd %q", requestedCWD)
	}
	scratchGone(t, read("pwd"), base)
	if got := read("data-home"); got == filepath.Dir(request.Config.OpenCodeAccounts[0].Home) {
		t.Errorf("sealed XDG_DATA_HOME reused configured data home %q", got)
	}
	if got := read("config-home"); got == "" || got == "ambient-config" {
		t.Errorf("sealed XDG_CONFIG_HOME = %q, want private config home", got)
	}
	equal(t, "sealed project config control", read("disable-project"), "1")
	equal(t, "sealed strict MCP control", read("strict-mcp"), "1")
}

func TestRunOpenCodeCollectsAllAssistantIDsAndAggregatesUsage(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	request := openCodeRequest(
		t,
		writeOpenCodeStub(t, opencodeValidEvents()),
		testEnv(capture, "PFM_TEST_TWO_ASSISTANTS=1"),
	)
	request.Schema = json.RawMessage(answerSchema)
	result := mustRun(t, request)
	equal(t, "final structured answer", result.Answer, `{"answer":"second"}`)
	// reasoning counts as output
	equal(t, "aggregated usage", result.Usage, &TokenUsage{Input: 10, Output: 8, CachedInput: 10, CacheCreation: 14})
	if result.TotalCostUSD == nil || *result.TotalCostUSD != 0.375 {
		t.Errorf("aggregated cost = %v, want 0.375", result.TotalCostUSD)
	}
	if gets := capturedLines(t, filepath.Join(capture, "assistant-gets")); len(gets) < 4 {
		t.Errorf(
			"schema collector did not wait for complete snapshots of both assistants: %d GET(s), want at least 4",
			len(gets),
		)
	}
}
