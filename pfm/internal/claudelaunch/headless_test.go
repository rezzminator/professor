package claudelaunch

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRenderHeadlessPayload(t *testing.T) {
	got, err := RenderHeadless(map[string]any{"theme": "x", "maxSubagentSpawnDepth": 3})
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(got), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["outputStyle"] != "default" || payload["theme"] != "x" {
		t.Errorf("payload=%#v", payload)
	}
	if payload["env"].(map[string]any)["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] != "3" {
		t.Errorf("payload=%#v", payload)
	}
	empty, err := RenderHeadless(nil)
	if err != nil ||
		empty != `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}` {
		t.Errorf("empty=%q err=%v", empty, err)
	}
	window, err := RenderHeadless(map[string]any{"autoCompactWindow": 250000})
	if err != nil ||
		window != `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"250000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}` {
		t.Errorf("window=%q err=%v", window, err)
	}
	helper, err := RenderHeadless(map[string]any{"helperModel": "claude-sonnet-5-5"})
	if err != nil ||
		helper != `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-sonnet-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}` {
		t.Errorf("helper=%q err=%v", helper, err)
	}
	over, err := RenderHeadlessOver(
		map[string]any{"theme": "account", "apiKeyHelper": "/opt/key-helper", "env": map[string]any{
			"ANTHROPIC_SMALL_FAST_MODEL": "account-model", "CLAUDE_CODE_TMUX_TRUECOLOR": "account",
		}},
		map[string]any{"theme": "run", "tmuxTruecolor": false},
		SkillFiles{},
	)
	var laid struct {
		Theme  string            `json:"theme"`
		Helper string            `json:"apiKeyHelper"`
		Env    map[string]string `json:"env"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(over), &laid)
	}
	_, truecolor := laid.Env["CLAUDE_CODE_TMUX_TRUECOLOR"]
	if err != nil || laid.Theme != "run" || laid.Helper != "/opt/key-helper" ||
		laid.Env["ANTHROPIC_SMALL_FAST_MODEL"] != "account-model" || truecolor {
		t.Errorf("over=%q err=%v, want the run over the account's overlay over the defaults", over, err)
	}
	// A per-run switch set off removes the default's variable, which Claude reads as on whatever its value.
	off, err := RenderHeadless(map[string]any{"tmuxTruecolor": false, "nativeCursor": false})
	if err != nil ||
		off != `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}` {
		t.Errorf("off=%q err=%v", off, err)
	}
	for _, value := range []any{"", "  ", "claude haiku", 5, true} {
		_, err := RenderHeadless(map[string]any{"helperModel": value})
		if err == nil || !strings.Contains(err.Error(), "helperModel") {
			t.Errorf("helperModel %#v error=%v", value, err)
		}
	}
	for key, value := range map[string]any{"unknown": true, "remoteControl": true, "permissionMode": "bypass", "binary": "claude", "systemPrompt": "professor"} {
		_, err := RenderHeadless(map[string]any{key: value})
		if err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s error=%v", key, err)
		}
	}
}

func TestRenderHeadlessCacheLifetimeMainChatOnly(t *testing.T) {
	for _, entry := range []struct {
		settings map[string]any
		want     map[string]string
	}{
		{
			map[string]any{"cache1h": true},
			map[string]string{"CACHE_LIVE_CONTROL_MAIN_TTL": "1h"},
		},
		{
			map[string]any{"cache1h": false},
			map[string]string{"CACHE_LIVE_CONTROL_MAIN_TTL": "5m"},
		},
		// No cache key passed: nothing is set, and the run scrubs the inherited
		// global switches, so Claude falls back to 5m for main and sub-agents.
		{nil, map[string]string{}},
	} {
		got, err := RenderHeadless(entry.settings)
		if err != nil {
			t.Fatal(err)
		}
		var payload struct{ Env map[string]string }
		if err := json.Unmarshal([]byte(got), &payload); err != nil {
			t.Fatal(err)
		}
		if env := cacheEnv(payload.Env); !reflect.DeepEqual(env, entry.want) {
			t.Errorf("settings=%v: cache env=%#v, want %#v", entry.settings, env, entry.want)
		}
	}
}

func TestParseSettings(t *testing.T) {
	got, err := ParseSettings([]byte(`{"claude":{"theme":"x","cache1h":false,"maxSubagentSpawnDepth":3}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got["theme"] != "x" || got["cache1h"] != false || got["maxSubagentSpawnDepth"].(json.Number) != "3" {
		t.Errorf("settings=%#v", got)
	}
	window, err := ParseSettings([]byte(`{"autoCompactWindow":250000}`))
	if err != nil {
		t.Fatal(err)
	}
	if window["autoCompactWindow"].(json.Number) != "250000" {
		t.Errorf("window settings=%#v err=%v", window, err)
	}
	helper, err := ParseSettings([]byte(`{"claude":{"helperModel":"claude-sonnet-5-5"}}`))
	if err != nil || helper["helperModel"] != "claude-sonnet-5-5" {
		t.Errorf("helper settings=%#v err=%v", helper, err)
	}
	for _, entry := range []struct{ raw, want string }{
		{`{"helperModel":""}`, "helperModel: expected a non-empty model name"},
		{`{"helperModel":"a b"}`, "helperModel"},
		{`{"helperModel":4}`, "helperModel"},
		{`{"alien":1}`, "alien"},
		{`{"cache1h":"yes"}`, "cache1h"},
		{`{"autoCompactWindow":0}`, "autoCompactWindow"},
		{`{"autoCompactWindow":"x"}`, "autoCompactWindow"},
		{`{"theme":"x"} {"theme":"y"}`, "trailing"},
	} {
		_, err := ParseSettings([]byte(entry.raw))
		if err == nil || !strings.Contains(err.Error(), entry.want) {
			t.Errorf("raw=%q error=%v", entry.raw, err)
		}
	}
}

// A retired claude key warns only when its value launches differently from the shipped defaults: the
// values v0.88.1 seeded into every machine file are silent, except nativeCursor false, which the
// defaults now turn on; null is silent and a value the knob cannot render keeps its warning.
func TestRetiredKnobChangesLaunch(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		changes     bool
	}{
		{"webSearchesPerSession", "9007199254740991", false},
		{"webSearchesPerSession", "7", true},
		{"autoCompactWindow", "100000", false},
		{"autoCompactWindow", "50000", true},
		{"helperModel", `"claude-haiku-5-5"`, false},
		{"helperModel", `"claude-sonnet-5-5"`, true},
		{"tmuxTruecolor", "true", false},
		{"tmuxTruecolor", "false", true},
		{"nativeCursor", "true", false},
		{"nativeCursor", "false", true},
		{"cleanupPeriodDays", "36500", false},
		{"cleanupPeriodDays", "30", true},
		{"maxSubagentSpawnDepth", "8", false},
		{"maxSubagentSpawnDepth", "3", true},
		{"maxConcurrentSubagents", "null", false},
		{"maxConcurrentSubagents", "0", false},
		{"maxConcurrentSubagents", "4", true},
		{"maxConcurrentSubagents", `"x"`, true},
	} {
		if got := RetiredKnobChangesLaunch(tc.name, json.RawMessage(tc.value)); got != tc.changes {
			t.Errorf("RetiredKnobChangesLaunch(%s, %s) = %t, want %t", tc.name, tc.value, got, tc.changes)
		}
	}
}
