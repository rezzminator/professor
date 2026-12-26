package run

import (
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// plainSettings is the --settings payload of a Claude run no caller passed a setting to.
const plainSettings = `{"cleanupPeriodDays":36500,"env":{"ANTHROPIC_SMALL_FAST_MODEL":"claude-haiku-5-5","CLAUDE_CODE_AUTO_COMPACT_WINDOW":"100000","CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF":"1","CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY":"1","CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":"1","CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":"0","CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"60","CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"8","CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"9007199254740991","CLAUDE_CODE_NATIVE_CURSOR":"1","CLAUDE_CODE_RETRY_WATCHDOG":"1","CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":"2","CLAUDE_CODE_TMUX_TRUECOLOR":"1","CLAUDE_DISABLE_ADOPT":"1","ENABLE_TOOL_SEARCH":"true","GOD_SPEED_COLOR":"claude"},"outputStyle":"default","showThinkingSummaries":true,"skillOverrides":{"anthropic-skills:android-widget-builder":"name-only","anthropic-skills:built-in-browser":"name-only","anthropic-skills:chrome-browser":"name-only","anthropic-skills:computer-use":"name-only","anthropic-skills:deep-research":"name-only","anthropic-skills:docs":"name-only","anthropic-skills:docx":"name-only","anthropic-skills:google-workspace":"name-only","anthropic-skills:import-memory":"name-only","anthropic-skills:iphone-widget-builder":"name-only","anthropic-skills:morning":"name-only","anthropic-skills:pdf":"name-only","anthropic-skills:pptx":"name-only","anthropic-skills:skill-creator":"name-only","anthropic-skills:xlsx":"name-only","claude-api":"name-only","claude-approvals":"name-only","code-review":"name-only","design:codebase":"name-only","design:test-suite":"name-only","design:ui-runbook":"name-only","eval-builder":"name-only","fewer-permission-prompts":"name-only","h:gh":"name-only","imagine":"name-only","init":"name-only","interaction-faults":"name-only","keybindings-help":"name-only","law:markdown":"name-only","live-audit":"name-only","loop":"name-only","pfm:init":"name-only","pfm:space":"name-only","run":"name-only","schedule":"name-only","security-review":"name-only","ship-local":"name-only","simplify":"name-only","steward":"name-only","update-config":"name-only","workflow-authoring":"name-only"},"skipAutoPermissionPrompt":true,"skipDangerousModePermissionPrompt":true,"skipWorkflowUsageWarning":true,"tui":"fullscreen"}`

// A Claude run's --settings carries what the caller passed and nothing the machine config holds.
func TestArgumentsUsesOnlyPassedClaudeSettings(t *testing.T) {
	machine := pfmconfig.Config{Claude: pfmconfig.ClaudePrefs{
		Theme: "from-config",
		Settings: map[string]any{"env": map[string]any{
			"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "9", "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS": "32",
		}},
	}}
	const (
		depth       = `"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":"`
		concurrent  = `"CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":"`
		searches    = `"CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":"`
		stopHookCap = `"CLAUDE_CODE_STOP_HOOK_BLOCK_CAP"`
		theme       = `"theme":"t","tui"`
	)
	for _, row := range []struct {
		name           string
		withoutAccount bool
		settings       map[string]any
		changes        []string // old, new pairs applied to plainSettings
	}{
		{"nothing passed", false, nil, nil},
		{"theme", false, map[string]any{"theme": "t"}, []string{`"tui"`, theme}},
		{"theme without account", true, map[string]any{"theme": "t"}, []string{`"tui"`, theme}},
		{"theme and spawn depth", false, map[string]any{"theme": "t", "maxSubagentSpawnDepth": 4}, []string{
			`"tui"`, theme, depth + `8"`, depth + `4"`,
		}},
		{"subagent caps", false, map[string]any{"maxSubagentSpawnDepth": 4, "maxConcurrentSubagents": 2}, []string{
			depth + `8"`, depth + `4"`, concurrent + `60"`, concurrent + `2"`,
		}},
		{"web searches", false, map[string]any{"webSearchesPerSession": 7}, []string{searches + `9007199254740991"`, searches + `7"`}},
		{"lean prompt", false, map[string]any{"systemPrompt": "lean"}, []string{
			stopHookCap, `"CLAUDE_CODE_SIMPLE_SYSTEM_PROMPT":"1",` + stopHookCap,
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			request := Request{
				Engine:         pfmengine.Claude,
				Config:         machine,
				Settings:       row.settings,
				WithoutAccount: row.withoutAccount,
			}
			if row.withoutAccount {
				request.Config = pfmconfig.Config{}
			}
			args, err := arguments(request)
			must(t, err)
			want := strings.NewReplacer(row.changes...).Replace(plainSettings)
			equal(t, "argv", strings.Join(args, " "), "-p --output-format json --settings "+want)
		})
	}
}

// Claude Code's own output style would double-apply a persona on top of pfm's system prompt, so every
// headless Claude run disables it; a Codex run takes no --settings at all.
func TestArgumentsCarriesDefaultOutputStyle(t *testing.T) {
	args, err := arguments(Request{Engine: pfmengine.Claude})
	must(t, err)
	parsed, err := claudelaunch.Parse(append([]string{"claude"}, args...))
	if err != nil || parsed.Settings["outputStyle"] != "default" {
		t.Fatalf("Claude args %#v lack default output style: %#v, %v", args, parsed.Settings, err)
	}
	codexArgs, err := arguments(Request{Engine: pfmengine.Codex})
	must(t, err)
	if slices.Contains(codexArgs, "--settings") {
		t.Fatalf("Codex args carried Claude's --settings flag: %#v", codexArgs)
	}
}

// A caller's own --settings (request.Args) once lost to the fleet's default payload appended behind
// it: the caller's value must survive and no second --settings may appear.
func TestArgumentsKeepsACallerSuppliedSettingsFlag(t *testing.T) {
	args, err := arguments(Request{
		Engine: pfmengine.Claude, Args: []string{"--settings", "/tmp/mine.json"},
		Settings: map[string]any{"callerFileWins": true},
	})
	must(t, err)
	var settings []string
	for index, arg := range args {
		if arg == "--settings" {
			settings = append(settings, args[index+1])
		}
	}
	if !slices.Equal(settings, []string{"/tmp/mine.json"}) {
		t.Fatalf("Claude args = %q, want exactly one --settings, the caller's", args)
	}
}
