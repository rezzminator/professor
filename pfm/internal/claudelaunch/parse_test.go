package claudelaunch

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParseRoundTripEveryKnob(t *testing.T) {
	home, machine := renderMachine(t)
	machine.Claude.Theme = "dark"
	machine.Claude.SystemPrompt = "professor"
	prompt := filepath.Join(t.TempDir(), "prompt.md")
	if err := os.WriteFile(prompt, []byte("prompt"), 0o600); err != nil {
		t.Fatal(err)
	}
	request := Request{
		Purpose:    PurposeInteractive,
		Home:       home,
		Account:    2,
		SessionID:  "S",
		Resume:     "R",
		Fork:       true,
		Name:       "named",
		Model:      "opus",
		Effort:     "high",
		PromptFile: prompt,
		Args:       []string{"hello"},
	}
	writeAccountSettings(t, machine.Accounts[1].ConfigDir, `{"tui":"fullscreen"}`)
	launch, parsed := renderParsed(t, request, machine)
	if !slices.Equal(parsed.Rest, request.Args) {
		t.Errorf("rest=%q", parsed.Rest)
	}
	for _, knob := range Knobs() {
		t.Run(knob.Name, func(t *testing.T) {
			if knob.Wire == WireUnset {
				if !slices.Contains(launch.Unset, knob.Target) {
					t.Errorf("unset lacks %s", knob.Target)
				}
				return
			}
			if knob.Wire == WireWrapper {
				if len(launch.Wrapper) != 4 || launch.Wrapper[1] != "internal" || launch.Wrapper[2] != "cost-launch" {
					t.Errorf("wrapper=%q, want the cost launcher", launch.Wrapper)
				}
				return
			}
			if knob.Wire == WireWrapperEnv {
				// Only the wrapper knows the sink's port, so Render itself sets none of these.
				if !slices.Contains(CostEnvNames(), knob.Target) {
					t.Errorf("%s is not among CostEnvNames", knob.Target)
				}
				for _, entry := range launch.Env {
					if strings.HasPrefix(entry, knob.Target+"=") {
						t.Errorf("Render set %s, which only the wrapper may set", entry)
					}
				}
				return
			}
			switch knob.Name {
			case "configDir":
				if !slices.Contains(launch.Env, "CLAUDE_CONFIG_DIR="+machine.Accounts[1].ConfigDir) {
					t.Error("config dir missing")
				}
			case "binary":
				if launch.Binary != machine.Claude.Binary {
					t.Errorf("binary=%q", launch.Binary)
				}
			case "cache1h":
				if !slices.Contains(launch.Env, "CACHE_LIVE_CONTROL_MAIN_TTL=1h") {
					t.Error("cache missing")
				}
			case "shell":
				// The jail pins a usable CLAUDE_CODE_SHELL (or none without a
				// bash), so the launch keeps it and adds nothing; shell_test.go
				// covers the assignment itself.
				for _, entry := range launch.Env {
					if strings.HasPrefix(entry, "CLAUDE_CODE_SHELL=") {
						t.Errorf("inherited shell overridden by %q", entry)
					}
				}
			case "systemPrompt":
				if parsed.PromptFile != prompt {
					t.Errorf("prompt=%q", parsed.PromptFile)
				}
			case "remoteControl":
				if !parsed.RemoteControl || parsed.RemoteControlName != "named" {
					t.Errorf("remote control=%v name=%q", parsed.RemoteControl, parsed.RemoteControlName)
				}
			case "env.CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS":
				if parsed.SettingsEnv["CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS"] != "60" {
					t.Error("concurrency missing")
				}
			case "env.CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH":
				if parsed.SettingsEnv["CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH"] != "8" {
					t.Error("depth missing")
				}
			case "env.CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION":
				if parsed.SettingsEnv["CLAUDE_CODE_MAX_WEB_SEARCHES_PER_SESSION"] != "9007199254740991" {
					t.Error("web cap missing")
				}
			case "env.CLAUDE_CODE_AUTO_COMPACT_WINDOW":
				if parsed.SettingsEnv["CLAUDE_CODE_AUTO_COMPACT_WINDOW"] != "100000" {
					t.Error("auto compact window missing")
				}
			case "env.ANTHROPIC_SMALL_FAST_MODEL":
				if parsed.SettingsEnv["ANTHROPIC_SMALL_FAST_MODEL"] != "claude-haiku-5-5" {
					t.Error("helper model missing")
				}
			case "env.CLAUDE_CODE_TMUX_TRUECOLOR":
				if parsed.SettingsEnv["CLAUDE_CODE_TMUX_TRUECOLOR"] != "1" {
					t.Error("truecolor missing")
				}
			case "env.CLAUDE_CODE_NATIVE_CURSOR":
				if parsed.SettingsEnv["CLAUDE_CODE_NATIVE_CURSOR"] != "1" {
					t.Errorf("native cursor=%q, want 1", parsed.SettingsEnv["CLAUDE_CODE_NATIVE_CURSOR"])
				}
			case "noFlicker":
				if parsed.SettingsEnv["CLAUDE_CODE_NO_FLICKER"] != "1" {
					t.Error("no-flicker missing")
				}
			case "env.CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS":
				if parsed.SettingsEnv["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"] != "0" {
					t.Error("agent teams missing")
				}
			case "env.CLAUDE_CODE_ENABLE_FUNCTION_HOOKS":
				if parsed.SettingsEnv["CLAUDE_CODE_ENABLE_FUNCTION_HOOKS"] != "1" {
					t.Error("function hooks missing")
				}
			case "outputStyle":
				if parsed.Settings["outputStyle"] != "default" {
					t.Error("output style missing")
				}
			case "theme":
				if parsed.Settings["theme"] != "dark" {
					t.Error("theme missing")
				}
			case "cleanupPeriodDays":
				if parsed.Settings["cleanupPeriodDays"] != float64(36500) {
					t.Error("cleanup missing")
				}
			case "showThinkingSummaries":
				if parsed.Settings["showThinkingSummaries"] != true {
					t.Errorf("showThinkingSummaries=%#v, want true", parsed.Settings["showThinkingSummaries"])
				}
			case "skipAutoPermissionPrompt", "skipDangerousModePermissionPrompt", "skipWorkflowUsageWarning":
				if parsed.Settings[knob.Name] != true {
					t.Errorf("%s=%#v, want true", knob.Name, parsed.Settings[knob.Name])
				}
			case "env.CLAUDE_CODE_DISABLE_BG_EXIT_HANDOFF", "env.CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY",
				"env.CLAUDE_CODE_RETRY_WATCHDOG", "env.CLAUDE_DISABLE_ADOPT":
				if name := knob.Name[len("env."):]; parsed.SettingsEnv[name] != "1" {
					t.Errorf("%s=%q, want 1", name, parsed.SettingsEnv[name])
				}
			case "env.CLAUDE_CODE_STOP_HOOK_BLOCK_CAP":
				if parsed.SettingsEnv["CLAUDE_CODE_STOP_HOOK_BLOCK_CAP"] != "2" {
					t.Errorf(
						"CLAUDE_CODE_STOP_HOOK_BLOCK_CAP=%q, want 2",
						parsed.SettingsEnv["CLAUDE_CODE_STOP_HOOK_BLOCK_CAP"],
					)
				}
			case "env.ENABLE_TOOL_SEARCH":
				if parsed.SettingsEnv["ENABLE_TOOL_SEARCH"] != "true" {
					t.Errorf("ENABLE_TOOL_SEARCH=%q, want true", parsed.SettingsEnv["ENABLE_TOOL_SEARCH"])
				}
			case "env.GOD_SPEED_COLOR":
				if parsed.SettingsEnv["GOD_SPEED_COLOR"] != "claude" {
					t.Errorf("GOD_SPEED_COLOR=%q, want claude", parsed.SettingsEnv["GOD_SPEED_COLOR"])
				}
			case "skillOverrides":
				if skills, _ := parsed.Settings["skillOverrides"].(map[string]any); !reflect.DeepEqual(
					skills,
					skillsBut(nil),
				) {
					t.Errorf("skillOverrides=%#v, want the shipped entries", parsed.Settings["skillOverrides"])
				}
			case "tui":
				if parsed.Settings["tui"] != "fullscreen" {
					t.Errorf("tui=%#v, want fullscreen", parsed.Settings["tui"])
				}
			case "hooks":
				var got, want []string
				for _, hook := range parsed.Hooks {
					got = append(got, hook.Name)
				}
				for _, hook := range HookTemplates(home) {
					want = append(want, hook.Name)
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("parsed hook names %q, want the registry's %q", got, want)
				}
			case "statusLine":
				if parsed.Settings[knob.Name] == nil {
					t.Error("status line missing")
				}
			case "mcp":
				if payload := mcpPayload(t, parsed.MCPConfig); payload != notesPayload {
					t.Errorf("mcp-config = %s, want %s", payload, notesPayload)
				}
			case "permissionMode":
				if !parsed.Autonomy {
					t.Error("autonomy missing")
				}
			case "model":
				if parsed.Model != "opus" {
					t.Errorf("model=%q", parsed.Model)
				}
			case "effort":
				if parsed.Effort != "high" {
					t.Errorf("effort=%q", parsed.Effort)
				}
			case "sessionID":
				if parsed.SessionID != "S" {
					t.Errorf("session=%q", parsed.SessionID)
				}
			case "resume":
				if parsed.Resume != "R" {
					t.Errorf("resume=%q", parsed.Resume)
				}
			case "fork":
				if !parsed.Fork {
					t.Error("fork missing")
				}
			case "name":
				if parsed.Name != "named" {
					t.Errorf("name=%q", parsed.Name)
				}
			default:
				t.Errorf("uncovered knob %s", knob.Name)
			}
		})
	}
}

// An inline --settings or --mcp-config that is not valid JSON costs only itself:
// the rest of the line still parses and Warnings names what was left out.
func TestParseMalformedInlineJSONIsKeptAndNamed(t *testing.T) {
	settings, err := Parse([]string{"claude", "--model", "opus", "--settings", "{"})
	wantSettings := Parsed{
		Model: "opus",
		Rest:  []string{"--settings", "{"},
		Warnings: []string{
			"--settings: unexpected end of JSON input; left to Claude as written",
		},
	}
	if err != nil || !reflect.DeepEqual(settings, wantSettings) {
		t.Errorf("--settings: Parse=%#v, error=%v; want %#v", settings, err, wantSettings)
	}
	mcp, err := Parse([]string{"claude", "--name", "seat", "--mcp-config", "{"})
	wantMCP := Parsed{
		Name:      "seat",
		MCPConfig: "{",
		Warnings:  []string{"--mcp-config: unexpected end of JSON input; kept as written"},
	}
	if err != nil || !reflect.DeepEqual(mcp, wantMCP) {
		t.Errorf("--mcp-config: Parse=%#v, error=%v; want %#v", mcp, err, wantMCP)
	}
}

// One malformed hook, env value or hooks object costs only itself: every other
// hook and env value of the same --settings is kept and the loss is named.
func TestParseOneBadHookOrEnvValueKeepsTheRest(t *testing.T) {
	good := `{"hooks":[{"type":"command","command":"/bin/pfm hook stop"}]}`
	badCommand := `{"hooks":[{"type":"command"}]}`
	parsed, err := Parse([]string{
		"claude",
		"--settings",
		`{"env":{"KEPT":"1","NUMBER":2,"FLAG":false,"UNSET":null,"BAD":[2],"OBJECT":{}},"hooks":{"Stop":[` + good + `,` + badCommand + `,"junk"],"Start":"junk"}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Hooks) != 1 || parsed.Hooks[0].Event != "Stop" || parsed.Hooks[0].Command != "/bin/pfm hook stop" {
		t.Errorf("hooks = %+v, want the one good Stop hook", parsed.Hooks)
	}
	if !reflect.DeepEqual(parsed.SettingsEnv, map[string]string{"KEPT": "1", "NUMBER": "2", "FLAG": "false"}) {
		t.Errorf("env = %v, want KEPT, NUMBER and FLAG", parsed.SettingsEnv)
	}
	want := []string{
		"--settings env.BAD: expected string, number or boolean; left out",
		"--settings env.OBJECT: expected string, number or boolean; left out",
		"--settings hooks: Stop: expected command string; left out",
		"--settings hooks: Stop: expected group object; left out",
		"--settings hooks: Start: expected groups; its hooks left out",
	}
	slices.Sort(want)
	got := slices.Clone(parsed.Warnings)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("warnings = %q, want %q", got, want)
	}
}

func TestParseUnknownFlagPairs(t *testing.T) {
	parsed, err := Parse([]string{"claude", "agents", "--format", "json", "--strange=yes", "tail"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(parsed.Rest, []string{"agents", "--format", "json", "--strange=yes", "tail"}) {
		t.Errorf("rest=%q", parsed.Rest)
	}
}

func TestParseValueFlags(t *testing.T) {
	for _, test := range []struct {
		name string
		argv []string
		want Parsed
		err  string
	}{
		{
			name: "equals form",
			argv: []string{"claude", "--system-prompt-file=/srv/p.md", "--resume=abc", `--settings={"outputStyle":"default"}`},
			want: Parsed{PromptFile: "/srv/p.md", Resume: "abc", Resumed: true, Settings: map[string]any{"outputStyle": "default"}},
		},
		{
			name: "bare resume before flag",
			argv: []string{"claude", "--resume", "--settings", `{"outputStyle":"default"}`},
			want: Parsed{Resumed: true, Settings: map[string]any{"outputStyle": "default"}},
		},
		{name: "bare resume last", argv: []string{"claude", "--resume"}, want: Parsed{Resumed: true}},
		{name: "required flag followed by flag", argv: []string{"claude", "--model", "--settings", "{}"}, err: "--model requires a value"},
		{name: "required flag last", argv: []string{"claude", "--model"}, err: "--model requires a value"},
		{name: "required empty equals value", argv: []string{"claude", "--system-prompt-file="}, err: "--system-prompt-file requires a value"},
		{
			name: "settings file",
			argv: []string{"claude", "--settings", "/srv/claude/settings.json"},
			want: Parsed{SettingsFile: "/srv/claude/settings.json", Rest: []string{"--settings", "/srv/claude/settings.json"}},
		},
		{
			name: "settings file equals",
			argv: []string{"claude", "--settings=/srv/settings.json"},
			want: Parsed{SettingsFile: "/srv/settings.json", Rest: []string{"--settings", "/srv/settings.json"}},
		},
		{
			name: "remaining equals flags",
			argv: []string{"claude", "--session-id=sid", "--name=seat", "--model=sonnet", "--effort=high", "--mcp-config=/srv/mcp.json"},
			want: Parsed{SessionID: "sid", Name: "seat", Model: "sonnet", Effort: "high", MCPConfig: "/srv/mcp.json"},
		},
		{
			name: "auto permission mode",
			argv: []string{"claude", "--allow-dangerously-skip-permissions", "--permission-mode", "auto"},
			want: Parsed{PermissionMode: "auto"},
		},
		{
			name: "permission mode equals",
			argv: []string{"claude", "--permission-mode=auto"},
			want: Parsed{PermissionMode: "auto"},
		},
		{name: "permission mode last", argv: []string{"claude", "--permission-mode"}, err: "--permission-mode requires a value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := Parse(test.argv)
			if test.err != "" {
				if err == nil || err.Error() != test.err {
					t.Fatalf("Parse error=%v, want %q", err, test.err)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("Parse=%#v, error=%v; want %#v", got, err, test.want)
			}
		})
	}
}

func TestNewSessionIDIsV4(t *testing.T) {
	id, err := NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Errorf("id=%q", id)
	}
}
