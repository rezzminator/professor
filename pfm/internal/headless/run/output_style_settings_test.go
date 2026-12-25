package run

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestArgumentsUsesOnlyPassedClaudeSettings(t *testing.T) {
	machine := pfmconfig.Config{Claude: pfmconfig.ClaudePrefs{
		Theme:    "from-config",
		Settings: map[string]any{"env": map[string]any{"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "9"}},
	}}
	for _, test := range []struct {
		name     string
		settings map[string]any
		want     string
	}{
		{"nothing passed", nil, `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}`},
		{"passed values", map[string]any{"theme": "t", "maxSubagentSpawnDepth": 4}, `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"4","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"theme":"t","tui":"fullscreen"}`},
		{"lean prompt", map[string]any{"systemPrompt": "lean"}, `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			args, err := arguments(Request{Engine: pfmengine.Claude, Config: machine, Settings: test.settings})
			if err != nil {
				t.Fatal(err)
			}
			for index, arg := range args {
				if arg != "--settings" || index+1 >= len(args) {
					continue
				}
				var got, want any
				if err := json.Unmarshal([]byte(args[index+1]), &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(test.want), &want); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("settings = %s, want %s", args[index+1], test.want)
				}
				return
			}
			t.Fatalf("missing settings in %q", args)
		})
	}
}

// pfm stages its own system prompt (--system-prompt-file / --system-prompt);
// Claude Code's own output style would otherwise double-apply a persona on
// top of it. Every headless Claude run — `pfm headless exec`, `pfm ask` — is
// a door of its own (it never renders through action.ClaudeSpawn), so it must
// disable Claude Code's output style too, the same as the fleet's other
// spawn door.
func TestArgumentsCarriesDefaultOutputStyle(t *testing.T) {
	args, err := arguments(Request{Engine: pfmengine.Claude})
	if err != nil {
		t.Fatalf("arguments() error = %v", err)
	}
	parsed, err := claudelaunch.Parse(append([]string{"claude"}, args...))
	if err != nil || parsed.Settings["outputStyle"] != "default" {
		t.Fatalf("Claude args %#v lack default output style: %#v, %v", args, parsed.Settings, err)
	}

	codexArgs, err := arguments(Request{Engine: pfmengine.Codex})
	if err != nil {
		t.Fatalf("arguments() error = %v", err)
	}
	for _, argument := range codexArgs {
		if argument == "--settings" {
			t.Fatalf("Codex args carried Claude's --settings flag: %#v", codexArgs)
		}
	}
}

// TestArgumentsKeepsACallerSuppliedSettingsFlag is the regression for the
// silently-discarded --settings bug: arguments() used to append LaunchArgs
// AFTER request.Args, so a caller-supplied --settings (a headless caller
// passing its own file through request.Args) lost to the fleet's own
// --settings {"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"} appended behind it. The caller's value
// must now survive and the fleet's default payload must not appear at all.
func TestArgumentsKeepsACallerSuppliedSettingsFlag(t *testing.T) {
	args, err := arguments(Request{
		Engine: pfmengine.Claude, Args: []string{"--settings", "/tmp/mine.json"},
		Settings: map[string]any{"callerFileWins": true},
	})
	if err != nil {
		t.Fatalf("arguments() error = %v", err)
	}
	if !containsPair(args, "--settings", "/tmp/mine.json") {
		t.Fatalf("Claude args %#v lack the caller's --settings value", args)
	}
	count := 0
	for _, argument := range args {
		if argument == "--settings" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("Claude args %#v carry %d --settings words, want exactly 1", args, count)
	}
}
