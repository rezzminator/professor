package claudelaunch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// TestRenderFoldsTheProjectsAndTheCallersSettings: the project's claude.settings and a caller's
// --settings (a file or inline JSON) reach Claude inside the one --settings the launch carries, never as
// a second flag pfm's own would override: the project's over the defaults and pfm's, the caller's over all.
func TestRenderFoldsTheProjectsAndTheCallersSettings(t *testing.T) {
	home, machine := renderMachine(t)
	file := filepath.Join(home, "mine.json")
	body := `{"env":{"OWNER_OWN":"1","CLAUDE_CODE_AGENT_TEAMS_MODE":"x"},"theme":"owner",` +
		`"hooks":{"Stop":[{"hooks":[{"type":"command","command":"owner-stop"}]}]}}`
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	projectBody := `{"env":{"PROJECT_OWN":"1","CLAUDE_CODE_AGENT_TEAMS_MODE":"project","CLAUDE_CODE_TMUX_TRUECOLOR":null},` +
		`"theme":"project",` +
		`"outputStyle":"project","showThinkingSummaries":false,` +
		`"hooks":{"Stop":[{"hooks":[{"type":"command","command":"project-stop"}]}]}}`
	project, err := DecodeOwnerSettings([]byte(projectBody), "claude.settings")
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		purpose Purpose
		args    []string
	}{
		{PurposeLauncher, []string{"--settings", file, "--verbose"}},
		{PurposeLauncher, []string{"--settings=" + file, "--verbose"}},
		{PurposeLauncher, []string{"--settings", body, "--verbose"}},
		// A query carries no pfm hooks, so the project's hooks object is the one the caller's join.
		{PurposeQuery, []string{"--settings", body, "--verbose"}},
	} {
		args := row.args
		t.Run(args[0], func(t *testing.T) {
			launch, err := Render(Request{Purpose: row.purpose, Home: home, Args: args, Settings: project}, machine)
			if err != nil {
				t.Fatal(err)
			}
			var payloads []string
			verbose := 0
			for index, word := range launch.Argv {
				if word == flagSettings {
					payloads = append(payloads, launch.Argv[index+1])
				} else if value, inline := strings.CutPrefix(word, flagSettings+"="); inline {
					payloads = append(payloads, value)
				}
				if word == "--verbose" {
					verbose++
				}
			}
			if len(payloads) != 1 || verbose != 1 {
				t.Fatalf("argv %q carries --settings %d times and --verbose %d times, want once each",
					launch.Argv, len(payloads), verbose)
			}
			var got struct {
				Theme    string            `json:"theme"`
				Style    string            `json:"outputStyle"`
				Thinking *bool             `json:"showThinkingSummaries"`
				Env      map[string]string `json:"env"`
				Hooks    map[string][]struct {
					Hooks []struct {
						Command string `json:"command"`
					} `json:"hooks"`
				} `json:"hooks"`
			}
			if err := json.Unmarshal([]byte(payloads[0]), &got); err != nil {
				t.Fatalf("--settings %q: %v", payloads[0], err)
			}
			stop := got.Hooks["Stop"]
			var commands []string
			for _, group := range stop {
				for _, hook := range group.Hooks {
					commands = append(commands, hook.Command)
				}
			}
			_, truecolor := got.Env["CLAUDE_CODE_TMUX_TRUECOLOR"]
			if got.Theme != "owner" || got.Style != "project" || got.Thinking == nil || *got.Thinking || truecolor ||
				got.Env["OWNER_OWN"] != "1" || got.Env["PROJECT_OWN"] != "1" ||
				got.Env["CLAUDE_CODE_AGENT_TEAMS_MODE"] != "x" || got.Env[envFunctionHooks] != "1" ||
				got.Env["CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS"] != "0" || len(commands) < 2 ||
				!reflect.DeepEqual(commands[len(commands)-2:], []string{"project-stop", "owner-stop"}) {
				t.Fatalf("--settings = theme %q, outputStyle %q, showThinkingSummaries %v, env %v, Stop hooks %q;"+
					" want the caller's theme, the project's outputStyle and showThinkingSummaries false, the"+
					" caller's and the project's env beside pfm's, the project's null removing the truecolor default,"+
					" and pfm's Stop hooks, the project's, then the"+
					" caller's", got.Theme, got.Style, got.Thinking, got.Env, commands)
			}
		})
	}
	fresh, err := DecodeOwnerSettings([]byte(projectBody), "claude.settings")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(project, fresh) {
		t.Errorf("Render wrote into the project's settings:\n%#v\nwant\n%#v", project, fresh)
	}
}

// TestSettingsArgvRefusesUnreadableSettings: a caller's settings pfm cannot read refuse the launch.
func TestSettingsArgvRefusesUnreadableSettings(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--settings", missing}, "--settings " + missing + ": read the settings file: open " + missing +
			": no such file or directory"},
		{[]string{"--settings", "{not json"}, "--settings inline JSON: not a JSON object (invalid character 'n'" +
			" looking for beginning of object key string)"},
		{[]string{"--settings", `{"hooks":[]}`}, `--settings inline JSON: "hooks" is not a JSON object`},
		{[]string{"--settings", `{"env":"X=1"}`}, `--settings inline JSON: "env" is not a JSON object`},
	} {
		_, _, err := settingsArgv(tc.args, nil, map[string]any{})
		if err == nil || err.Error() != tc.want {
			t.Errorf("settingsArgv(%q) error = %v, want %q", tc.args, err, tc.want)
		}
	}
	rest, payload, err := settingsArgv([]string{"--", "--settings", "x"}, nil, map[string]any{})
	if err != nil || !reflect.DeepEqual(rest, []string{"--", "--settings", "x"}) || payload != "{}" {
		t.Errorf("after --: rest %q payload %q err %v, want the words untouched", rest, payload, err)
	}
}

// The layered claude.settings: the machine's, then the project's, over the shipped defaults, each key
// merged as a caller's --settings is.
func TestEffectiveSettingsLayersOverTheDefaults(t *testing.T) {
	machine := map[string]any{"cleanupPeriodDays": float64(90), "env": map[string]any{"A": "machine", "B": "machine"}}
	// A null turns off the shipped default under it.
	project := map[string]any{
		"env":         map[string]any{"B": "project", "CLAUDE_CODE_TMUX_TRUECOLOR": nil},
		"outputStyle": "terse",
	}
	layered, err := pfmconfig.LayerClaudeSettings(nil, machine, project)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"cleanupPeriodDays": float64(90), "outputStyle": "terse",
		"env": map[string]any{"A": "machine", "B": "project", "CLAUDE_CODE_TMUX_TRUECOLOR": nil},
	}
	if !reflect.DeepEqual(layered, want) {
		t.Fatalf("pfmconfig.LayerClaudeSettings = %#v, want %#v", layered, want)
	}
	if machine["env"].(map[string]any)["B"] != "machine" {
		t.Fatalf("pfmconfig.LayerClaudeSettings wrote into its first layer: %#v", machine)
	}
	// A top-level null turns off the shipped default under it the same way: the key leaves the launch.
	if tui, carried := EffectiveSettings(nil)["tui"]; tui != "fullscreen" || !carried {
		t.Errorf("EffectiveSettings(nil) tui = %#v (carried %v), want the shipped fullscreen", tui, carried)
	}
	if tui, carried := EffectiveSettings(map[string]any{"tui": nil})["tui"]; carried {
		t.Errorf("EffectiveSettings tui null carries %#v, want the key gone", tui)
	}
	if none, err := pfmconfig.LayerClaudeSettings(nil, nil); none != nil || err != nil {
		t.Fatalf("pfmconfig.LayerClaudeSettings of no layer = %#v, %v; want nil", none, err)
	}
	env := EffectiveEnv(layered)
	_, truecolor := env["CLAUDE_CODE_TMUX_TRUECOLOR"]
	if env["A"] != "machine" || env["B"] != "project" || env["ANTHROPIC_SMALL_FAST_MODEL"] != "claude-haiku-5-5" ||
		truecolor || len(env) != 17 {
		t.Fatalf("EffectiveEnv = %#v", env)
	}
	for _, tc := range []struct {
		claude map[string]any
		days   int
		err    string
	}{
		{nil, 36500, ""},
		{map[string]any{"cleanupPeriodDays": float64(1)}, 1, ""},
		{map[string]any{"cleanupPeriodDays": float64(0)}, 0, "claude.settings.cleanupPeriodDays must be a positive whole number of days, got 0"},
		{map[string]any{"cleanupPeriodDays": 1.5}, 0, "claude.settings.cleanupPeriodDays must be a positive whole number of days, got 1.5"},
		{map[string]any{"cleanupPeriodDays": "30"}, 0, "claude.settings.cleanupPeriodDays must be a positive whole number of days, got 30"},
	} {
		days, err := CleanupPeriodDays(tc.claude)
		if days != tc.days || (err == nil) != (tc.err == "") || err != nil && err.Error() != tc.err {
			t.Errorf("CleanupPeriodDays(%v) = %d, %v; want %d, %q", tc.claude, days, err, tc.days, tc.err)
		}
	}
}

// settingsPayload is the one --settings value launch carries.
func settingsPayload(t *testing.T, launch Launch) string {
	t.Helper()
	for index, word := range launch.Argv {
		if word == flagSettings && index+1 < len(launch.Argv) {
			return launch.Argv[index+1]
		}
	}
	t.Fatalf("argv %q carries no %s", launch.Argv, flagSettings)
	return ""
}

// An account's claude.settings rides that account's --settings, laid over the machine's and the
// project's; another account's launch line stays byte for byte the one it had without it.
func TestRenderLaysTheAccountsSettingsLast(t *testing.T) {
	home, plain := renderMachine(t)
	machine := plain
	machine.Claude.Settings = map[string]any{"env": map[string]any{"MACHINE_OWN": "1", "MODEL": "machine"}}
	plain.Claude.Settings = machine.Claude.Settings
	machine.Accounts = append([]pfmconfig.Account(nil), plain.Accounts...)
	prefs := machine.Claude
	prefs.Settings = map[string]any{
		"apiKeyHelper": "/opt/key-helper",
		"env":          map[string]any{"MODEL": "account", "ANTHROPIC_BASE_URL": "https://gateway.example.test"},
	}
	machine.Accounts[0].Claude = &prefs
	project := map[string]any{"env": map[string]any{"PROJECT_OWN": "1", "MODEL": "project"}, "outputStyle": "project"}
	for _, row := range []struct {
		name     string
		settings map[string]any
		byDir    bool // the launcher states the account's config dir alone
		purpose  Purpose
		args     []string
		want     map[string]string // env variables and top-level strings the payload carries
	}{
		{"machine then account", nil, false, PurposeLauncher, nil, map[string]string{
			"apiKeyHelper": "/opt/key-helper", "MACHINE_OWN": "1", "MODEL": "account",
			"ANTHROPIC_BASE_URL": "https://gateway.example.test", "PROJECT_OWN": "", "outputStyle": "default",
		}},
		{"persona then account", project, false, PurposeLauncher, nil, map[string]string{
			"apiKeyHelper": "/opt/key-helper", "MACHINE_OWN": "", "MODEL": "account",
			"ANTHROPIC_BASE_URL": "https://gateway.example.test", "PROJECT_OWN": "1", "outputStyle": "project",
		}},
		{"persona then account by config dir", project, true, PurposeLauncher, nil, map[string]string{
			"apiKeyHelper": "/opt/key-helper", "MACHINE_OWN": "", "MODEL": "account",
			"ANTHROPIC_BASE_URL": "https://gateway.example.test", "PROJECT_OWN": "1", "outputStyle": "project",
		}},
		{"caller over account, on a query", nil, false, PurposeQuery, []string{
			flagSettings, `{"env":{"MODEL":"caller"}}`,
		}, map[string]string{
			"apiKeyHelper": "/opt/key-helper", "MACHINE_OWN": "1", "MODEL": "caller",
			"ANTHROPIC_BASE_URL": "https://gateway.example.test", "PROJECT_OWN": "", "outputStyle": "default",
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			request := Request{Purpose: row.purpose, Home: home, Account: 1, Settings: row.settings, Args: row.args}
			if row.byDir {
				request.Account, request.ConfigDir = 0, machine.Accounts[0].ConfigDir
			}
			launch, err := Render(request, machine)
			if err != nil {
				t.Fatal(err)
			}
			payload := settingsPayload(t, launch)
			var got struct {
				APIKeyHelper string            `json:"apiKeyHelper"`
				OutputStyle  string            `json:"outputStyle"`
				Env          map[string]string `json:"env"`
			}
			if err := json.Unmarshal([]byte(payload), &got); err != nil {
				t.Fatalf("--settings %q: %v", payload, err)
			}
			carried := map[string]string{"apiKeyHelper": got.APIKeyHelper, "outputStyle": got.OutputStyle}
			for _, name := range []string{"MACHINE_OWN", "MODEL", "ANTHROPIC_BASE_URL", "PROJECT_OWN"} {
				carried[name] = got.Env[name]
			}
			if !reflect.DeepEqual(carried, row.want) {
				t.Fatalf("--settings carries %v, want %v\npayload %s", carried, row.want, payload)
			}
		})
	}
	// The other account's launch drops the names the overlay sets from what it inherits; the owner's keeps them.
	for account, want := range map[int]bool{1: false, 2: true} {
		launch, err := Render(Request{Purpose: PurposeLauncher, Home: home, Account: account}, machine)
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Contains(launch.Unset, "MODEL"); got != want {
			t.Errorf("account %d Unset holds MODEL = %v, want %v: %q", account, got, want, launch.Unset)
		}
	}
	for _, settings := range []map[string]any{nil, project} {
		request := Request{Purpose: PurposeLauncher, Home: home, Account: 2, Settings: settings}
		with, err := Render(request, machine)
		if err != nil {
			t.Fatal(err)
		}
		without, err := Render(request, plain)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := settingsPayload(t, with), settingsPayload(t, without); got != want {
			t.Errorf("account 2 --settings = %s, want the overlay-free %s", got, want)
		}
	}
}
