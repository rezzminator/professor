//go:build jail

package run

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func opencodePluginHarness() string {
	return `node --input-type=module <<'NODE'
import fs from "node:fs"

const capture = process.env.CAPTURE_DIR
const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
if (!Array.isArray(config.plugin) || config.plugin.length !== 1) throw new Error("missing plugin URL")
const module = await import(config.plugin[0])
const replies = []
const hooks = await module.default({client: {postSessionIdPermissionsPermissionId: async (value) => {replies.push(value); return {data: true}}}})
if (typeof hooks.config !== "function") throw new Error("missing config hook")

const loadedConfig = {
  permission: {"*": "allow", bash: "deny", write: "deny"},
  agent: {build: {permission: {read: "deny"}}},
  mcp: {inherited: {type: "remote"}},
  share: "enabled",
  snapshot: true,
}
hooks.config(loadedConfig)
if (loadedConfig.share !== "disabled" || loadedConfig.snapshot !== false) throw new Error("session persistence controls were not applied")
fs.writeFileSync(capture + "/plugin-config.json", JSON.stringify(loadedConfig))

const systemOutput = {system: ["inherited", "second"]}
const originalSystem = systemOutput.system
await hooks["experimental.chat.system.transform"]({}, systemOutput)
if (systemOutput.system !== originalSystem) throw new Error("system transform replaced output.system")
fs.writeFileSync(capture + "/plugin-system.json", JSON.stringify({same: systemOutput.system === originalSystem, system: systemOutput.system}))

const primingOutput = {message: {format: {type: "json_schema", schema: {type: "object"}, retryCount: 2}, tools: {}}}
await hooks["chat.message"]({sessionID: "schema-seed"}, primingOutput)
const messageOutput = {message: {id: "user", format: {type: "text"}, tools: {bash: true, read: true, edit: true, write: true, patch: true, server_tool: true, remote_extra: true, StructuredOutput: false, unrelated: true}}}
await hooks["chat.message"]({sessionID: "run"}, messageOutput)
fs.writeFileSync(capture + "/plugin-message.json", JSON.stringify(messageOutput))

const childMessageOutput = {message: {id: "child-user", format: {type: "text"}, tools: {bash: true}}}
await hooks["chat.message"]({sessionID: "child"}, childMessageOutput)
if (childMessageOutput.message.format.type !== "text") throw new Error("child session inherited the primary schema format")

await hooks.event({event: {type: "permission.asked", properties: {sessionID: "unrelated", id: "skip"}}})
await hooks.event({event: {type: "permission.asked", properties: {sessionID: "run", id: "main-ask"}}})
await hooks.event({event: {type: "permission.asked", properties: {sessionID: "child", id: "child-ask"}}})
if (JSON.stringify(replies) !== JSON.stringify([{path: {id: "run", permissionID: "main-ask"}, body: {response: "reject"}}, {path: {id: "child", permissionID: "child-ask"}, body: {response: "reject"}}])) throw new Error("headless permissions were not rejected for the active sessions")

process.env.PFM_OPENCODE_AUTO_PERMISSION = "1"
const autoReplies = []
const autoHooks = await module.default({client: {postSessionIdPermissionsPermissionId: async (value) => {autoReplies.push(value); return {data: true}}}})
await autoHooks["chat.message"]({sessionID: "auto"}, {message: {id: "auto-user"}})
await autoHooks.event({event: {type: "permission.asked", properties: {sessionID: "auto", id: "auto-ask"}}})
if (autoReplies[0]?.body.response !== "once") throw new Error("native auto permission was not approved once")
delete process.env.PFM_OPENCODE_AUTO_PERMISSION

const messagesOutput = {messages: [{info: {role: "user", tools: {bash: false, edit: false, server_tool: false, remote_extra: true}}}]}
await hooks["experimental.chat.messages.transform"]({}, messagesOutput)
const transformedTools = messagesOutput.messages[0].info.tools
if (transformedTools.bash !== true || transformedTools.edit !== false || transformedTools.server_tool !== true || transformedTools.remote_extra !== false) throw new Error("chat messages transform did not preserve the requested mask")
fs.writeFileSync(capture + "/plugin-messages-transform.json", JSON.stringify({tools: {bash: transformedTools.bash, edit: transformedTools.edit, server_tool: transformedTools.server_tool, remote_extra: transformedTools.remote_extra}}))

const assistantPath = process.env.PFM_OPENCODE_ASSISTANTS_FILE
if (assistantPath) {
  const beforeChild = fs.readFileSync(assistantPath, "utf8")
  await hooks.event({event: {type: "message.updated", properties: {info: {sessionID: "child", role: "assistant", parentID: "child-user", id: "child-assistant"}}}})
  if (fs.readFileSync(assistantPath, "utf8") !== beforeChild) throw new Error("child session changed the primary assistant marker")
}
NODE
` + opencodeValidEvents()
}

func TestRunOpenCodeLoadsPluginAndAppliesControlsThroughNode(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	binary := writeOpenCodeStub(t, opencodePluginHarness()+`
for name in OPENCODE_PURE OPENCODE_CONFIG OPENCODE_CONFIG_DIR; do
  if printenv "$name" >/dev/null 2>&1; then printf '%s=present\n' "$name" >> "$CAPTURE_DIR/env"; else printf '%s=absent\n' "$name" >> "$CAPTURE_DIR/env"; fi
done
printf '%s\n' "$XDG_DATA_HOME" > "$CAPTURE_DIR/data-home"
if [ -f "$XDG_DATA_HOME/opencode/auth.json" ]; then cat "$XDG_DATA_HOME/opencode/auth.json" > "$CAPTURE_DIR/auth.json"; fi`)
	accountHome := opencodeHome(t)
	must(
		t,
		os.WriteFile(
			filepath.Join(accountHome, "auth.json"),
			[]byte(`{"tokens":{"access_token":"fixture-auth"}}`),
			0o600,
		),
	)
	config := opencodeMachine(binary, accountHome)
	config.Ask.Prefs = map[pfmengine.ID]pfmconfig.EnginePrefs{
		pfmengine.OpenCode: {Model: "gpt-5.6-luna", Effort: "high"},
	}
	system := "replacement system"
	schema := json.RawMessage(`{"type":"object","required":["answer"],"properties":{"answer":{"type":"string"}}}`)
	settings := "user"
	result, err := Run(context.Background(), Request{
		Config: config, Engine: pfmengine.OpenCode, Account: 7, Prompt: "hello", TempDir: t.TempDir(),
		CWD: t.TempDir(), SystemPrompt: &system, Schema: schema,
		Tools: stringPtr("bash,read,mcp__server__tool"), SettingsSources: &settings,
		StrictMCP: true, NoSessionPersistence: true, Env: testEnv(capture,
			"CAPTURE_DIR="+capture,
			"PFM_OPENCODE_PERMISSION_JSON=ambient-permission",
			"OPENCODE_PURE=1", "OPENCODE_CONFIG=ambient-config", "OPENCODE_CONFIG_DIR=ambient-dir"),
	})
	if err != nil {
		requests, _ := os.ReadFile(filepath.Join(capture, "requests"))
		t.Fatalf("OpenCode Run() error = %v; server requests = %q", err, string(requests))
	}
	equal(t, "result engine", result.Engine, pfmengine.OpenCode)
	equal(t, "answer", result.Answer, `{"answer":"answer"}`)
	equal(t, "usage", result.Usage, &TokenUsage{Input: 4, Output: 3, CachedInput: 3, CacheCreation: 5})
	if result.TotalCostUSD == nil || *result.TotalCostUSD != 0.125 {
		t.Errorf("cost = %v, want 0.125", result.TotalCostUSD)
	}
	object := func(name string) map[string]any {
		var value map[string]any
		must(t, json.Unmarshal(mustRead(t, filepath.Join(capture, name)), &value))
		return value
	}
	// fields checks the named keys of a JSON object, nil for absent.
	fields := func(what string, value any, want map[string]any) {
		t.Helper()
		got, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("%s = %#v, want an object", what, value)
		}
		for key, expected := range want {
			equal(t, what+"."+key, got[key], expected)
		}
	}
	plugin := object("plugin-config.json")
	fields("permission overlay", plugin["permission"], map[string]any{
		"*": "allow", "bash": "deny", "write": "deny", "StructuredOutput": "allow",
	})
	build, _ := plugin["agent"].(map[string]any)["build"].(map[string]any)
	fields("agent permission overlay", build["permission"], map[string]any{"read": "deny", "StructuredOutput": "allow"})
	fields("strict MCP servers", plugin["mcp"], map[string]any{"inherited": nil})
	fields("no-session persistence controls", any(plugin), map[string]any{"share": "disabled", "snapshot": false})
	transform := object("plugin-system.json")
	equal(t, "system transform kept the host's array", transform["same"], any(true))
	equal(t, "system prompt", fmt.Sprint(transform["system"]), "[replacement system]")
	message, _ := object("plugin-message.json")["message"].(map[string]any)
	fields("per-message tool mask", message["tools"], map[string]any{
		"bash": true, "read": true, "server_tool": true, "StructuredOutput": true,
		"edit": false, "write": false, "patch": false, "remote_extra": false, "unrelated": false,
	})
	fields("message format", message["format"], map[string]any{"type": "json_schema", "retryCount": float64(2)})
	if _, ok := message["format"].(map[string]any)["schema"].(map[string]any); !ok {
		t.Errorf("message schema missing: %#v", message["format"])
	}
	fields("chat messages transform mask", object("plugin-messages-transform.json")["tools"], map[string]any{
		"bash": true, "edit": false, "server_tool": true, "remote_extra": false,
	})
	equal(t, "preflight catalog requests", captured(t, filepath.Join(capture, "catalog")), "GET")
	if gets := capturedLines(t, filepath.Join(capture, "assistant-gets")); len(gets) < 2 {
		t.Errorf("schema collector accepted an incomplete snapshot after %d GET(s), want a retry", len(gets))
	}
	for _, line := range capturedLines(t, filepath.Join(capture, "env")) {
		if strings.HasSuffix(line, "=present") {
			t.Errorf("ambient OpenCode control leaked into child: %q", line)
		}
	}
	equal(
		t,
		"staged auth",
		captured(t, filepath.Join(capture, "auth.json")),
		`{"tokens":{"access_token":"fixture-auth"}}`,
	)
	if got := captured(t, filepath.Join(capture, "data-home")); got == filepath.Dir(accountHome) {
		t.Errorf("no-session run reused account data home %q", got)
	}
}

func TestRunOpenCodeExplicitEmptyToolsDenyKnownAndDynamicTools(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	binary := writeOpenCodeStub(t, `node --input-type=module <<'NODE'
import fs from "node:fs"
const config = JSON.parse(process.env.OPENCODE_CONFIG_CONTENT)
const module = await import(config.plugin[0])
const hooks = await module.default({})
const output = {message: {id: "user", format: {type: "text"}, tools: {bash: true, server_tool: true, remote_extra: true, unrelated: true}}}
await hooks["chat.message"]({sessionID: "run"}, output)
fs.writeFileSync(process.env.CAPTURE_DIR + "/empty-tools.json", JSON.stringify(output.message.tools))
NODE
`+opencodeValidEvents())
	result, err := Run(context.Background(), Request{
		Config: opencodeMachine(binary, opencodeHome(t)), Engine: pfmengine.OpenCode,
		TempDir: t.TempDir(), Prompt: "hello", Tools: stringPtr(""), Env: testEnv(capture, "CAPTURE_DIR="+capture),
	})
	must(t, err)
	equal(t, "answer", result.Answer, "answer")
	var tools map[string]any
	must(t, json.Unmarshal(mustRead(t, filepath.Join(capture, "empty-tools.json")), &tools))
	for _, name := range []string{"bash", "server_tool", "remote_extra", "unrelated"} {
		equal(t, "explicit empty tool selection "+name, tools[name], any(false))
	}
}
