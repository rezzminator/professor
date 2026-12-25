package claudelaunch

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// nameOnlySkills are the skills the shipped defaults list by name only.
var nameOnlySkills = []string{
	"anthropic-skills:android-widget-builder",
	"anthropic-skills:built-in-browser",
	"anthropic-skills:chrome-browser",
	"anthropic-skills:computer-use",
	"anthropic-skills:deep-research",
	"anthropic-skills:docs",
	"anthropic-skills:docx",
	"anthropic-skills:google-workspace",
	"anthropic-skills:import-memory",
	"anthropic-skills:iphone-widget-builder",
	"anthropic-skills:morning",
	"anthropic-skills:pdf",
	"anthropic-skills:pptx",
	"anthropic-skills:skill-creator",
	"anthropic-skills:xlsx",
	"claude-api",
	"claude-approvals",
	"code-review",
	"design:codebase",
	"design:test-suite",
	"design:ui-runbook",
	"eval-builder",
	"fewer-permission-prompts",
	"h:gh",
	"imagine",
	"init",
	"interaction-faults",
	"keybindings-help",
	"law:markdown",
	"live-audit",
	"loop",
	"pfm:init",
	"pfm:space",
	"run",
	"schedule",
	"security-review",
	"ship-local",
	"simplify",
	"steward",
	"update-config",
	"workflow-authoring",
}

// skillsBut is the shipped skillOverrides without the dropped names, with set laid over it.
func skillsBut(set map[string]any, dropped ...string) map[string]any {
	skills := map[string]any{}
	for _, name := range nameOnlySkills {
		skills[name] = "name-only"
	}
	for _, name := range dropped {
		delete(skills, name)
	}
	maps.Copy(skills, set)
	return skills
}

func TestLaunchSkillOverrides(t *testing.T) {
	overrides := func(entries any) map[string]any { return map[string]any{"skillOverrides": entries} }
	for _, row := range []struct {
		name                  string
		machine, account      map[string]any
		caller                string
		store, project, local string
		// checkout puts the chat below a repository root ("subdirectory") or in a linked worktree of it
		// ("worktree"); rootProject and rootLocal are that root's settings files.
		checkout, rootProject, rootLocal string
		want                             any
	}{
		{name: "shipped", want: skillsBut(nil)},
		{
			name:    "one changed, one added",
			machine: overrides(map[string]any{"init": "off", "fixture-skill": "name-only"}),
			want:    skillsBut(map[string]any{"init": "off", "fixture-skill": "name-only"}),
		},
		{name: "one dropped by null", machine: overrides(map[string]any{"init": nil}), want: skillsBut(nil, "init")},
		{name: "whole key dropped", machine: overrides(nil), want: nil},
		{
			name:    "an entry above a dropped key brings the others back",
			machine: overrides(nil),
			account: overrides(map[string]any{"init": "off"}),
			want:    skillsBut(map[string]any{"init": "off"}),
		},
		{
			name:        "the repository root's local file, from below it",
			checkout:    "subdirectory",
			rootProject: `{"skillOverrides":{"loop":"off"}}`,
			rootLocal:   `{"skillOverrides":{"init":"on"}}`,
			want:        skillsBut(nil, "init"),
		},
		{
			name:      "the main checkout's local file, from a linked worktree",
			checkout:  "worktree",
			rootLocal: `{"skillOverrides":{"init":"on"}}`,
			want:      skillsBut(nil, "init"),
		},
		{
			name:    "account over machine, caller over both",
			machine: overrides(map[string]any{"init": "off", "loop": "off", "run": "off"}),
			account: overrides(map[string]any{"loop": "on", "run": "on"}),
			caller:  `{"skillOverrides":{"run":null}}`,
			want:    skillsBut(map[string]any{"init": "off", "loop": "on"}, "run"),
		},
		{
			name:    "the user's own choices in each of Claude Code's files",
			store:   `{"skillOverrides":{"init":"on"}}`,
			project: `{"skillOverrides":{"loop":"off"}}`,
			local:   `{"skillOverrides":{"run":"user-invocable-only","schedule":null}}`,
			want:    skillsBut(nil, "init", "loop", "run"),
		},
		{
			name:    "an owner's entry stands over the user's file",
			machine: overrides(map[string]any{"init": "off"}),
			local:   `{"skillOverrides":{"init":"on"}}`,
			want:    skillsBut(map[string]any{"init": "off"}),
		},
		{name: "empty and broken files", store: " ", project: "{", local: `{"theme":"x"}`, want: skillsBut(nil)},
	} {
		t.Run(row.name, func(t *testing.T) {
			home, machine := renderMachine(t)
			machine.Claude.Settings = row.machine
			root, dir := skillCheckout(t, row.checkout)
			configDir := ""
			for index := range machine.Accounts {
				if machine.Accounts[index].ID == 2 {
					configDir = machine.Accounts[index].ConfigDir
					if row.account != nil {
						machine.Accounts[index].Claude = &pfmconfig.ClaudePrefs{Settings: row.account}
					}
				}
			}
			for _, path := range []string{filepath.Join(root, ".claude"), filepath.Join(dir, ".claude")} {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string]string{
				filepath.Join(configDir, "settings.json"):            row.store,
				filepath.Join(dir, ".claude", "settings.json"):       row.project,
				filepath.Join(dir, ".claude", "settings.local.json"): row.local,
			}
			if row.checkout != "" {
				files[filepath.Join(root, ".claude", "settings.json")] = row.rootProject
				files[filepath.Join(root, ".claude", "settings.local.json")] = row.rootLocal
			}
			for path, body := range files {
				if body == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			request := Request{Purpose: PurposeInteractive, Home: home, Account: 2, SessionID: "S", Dir: dir}
			if row.caller != "" {
				request.Args = []string{"--settings", row.caller}
			}
			_, parsed := renderParsed(t, request, machine)
			if got := parsed.Settings["skillOverrides"]; !reflect.DeepEqual(got, row.want) {
				t.Errorf("Render skillOverrides = %#v, want %#v", got, row.want)
			}
			if row.caller != "" {
				return
			}
			headless, err := RenderHeadlessOver(
				machine.EffectiveClaude(2).Settings, nil, SkillFiles{ConfigDir: configDir, Dir: dir})
			if err != nil {
				t.Fatal(err)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(headless), &payload); err != nil {
				t.Fatal(err)
			}
			if got := payload["skillOverrides"]; !reflect.DeepEqual(got, row.want) {
				t.Errorf("headless skillOverrides = %#v, want %#v", got, row.want)
			}
		})
	}
}

// skillCheckout is a repository root and the chat's directory: one and the same for "", a directory below the
// root for "subdirectory", a linked worktree of it for "worktree".
func skillCheckout(t *testing.T, kind string) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	if kind == "" {
		return root, root
	}
	admin := filepath.Join(root, ".git", "worktrees", "linked")
	if err := os.MkdirAll(admin, 0o700); err != nil {
		t.Fatal(err)
	}
	if kind == "subdirectory" {
		return root, filepath.Join(root, "pkg")
	}
	dir = t.TempDir()
	for path, body := range map[string]string{
		filepath.Join(admin, "commondir"): "../..\n",
		filepath.Join(dir, ".git"):        "gitdir: " + admin + "\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, dir
}

// pfm config claude shows the merged entries, not the owner's alone.
func TestResolveShowsMergedSkillOverrides(t *testing.T) {
	_, machine := renderMachine(t)
	for _, row := range []struct {
		settings map[string]any
		want     map[string]any
		unset    bool
		won      string
	}{
		{nil, skillsBut(nil), false, "constant"},
		{map[string]any{"skillOverrides": map[string]any{"init": nil}}, skillsBut(nil, "init"), false, "config"},
		{map[string]any{"skillOverrides": nil}, nil, true, "config"},
	} {
		machine.Claude.Settings = row.settings
		want := "unset"
		if !row.unset {
			encoded, err := json.Marshal(row.want)
			if err != nil {
				t.Fatal(err)
			}
			want = string(encoded)
		}
		found := false
		for _, resolved := range Resolve(machine, 0) {
			if resolved.Knob.Target != "skillOverrides" {
				continue
			}
			found = true
			if resolved.Value != want || resolved.Won != row.won {
				t.Errorf("settings %v: value %q source %q, want %q %q",
					row.settings, resolved.Value, resolved.Won, want, row.won)
			}
		}
		if !found {
			t.Errorf("settings %v: no skillOverrides row", row.settings)
		}
	}
}
