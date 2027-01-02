package installer

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

func TestClaudeHookTemplatesMatchLaunchRegistry(t *testing.T) {
	home := t.TempDir()
	var want []ExpectedHook
	rows := claudelaunch.HookJobs(home)
	for _, hook := range claudelaunch.HookTemplates(home) {
		if hook.Name == hook.Event {
			rows = append(rows, hook)
		}
	}
	for _, hook := range rows {
		want = append(
			want,
			ExpectedHook{
				Event:   hook.Event,
				Matcher: hook.Matcher,
				Command: hook.Command,
				Name:    hook.Name,
				Async:   hook.Async,
			},
		)
	}
	if got := claudeHookTemplates(home); !reflect.DeepEqual(got, want) {
		t.Errorf("installer templates=%#v, registry=%#v", got, want)
	}
}

func TestClaudeHookTemplatesIncludesCommandIntercept(t *testing.T) {
	t.Parallel()
	home := filepath.Join("neutral", "home")
	templates := claudeHookTemplates(home)
	if got := commandByName(templates, "command-intercept"); got != home+"/.local/bin/pfm internal command-intercept" {
		t.Fatalf("command-intercept command=%q", got)
	}
	found := false
	for _, template := range templates {
		if template.Name != "command-intercept" {
			continue
		}
		found = true
		if template.Event != "UserPromptSubmit" || template.Matcher != "" {
			t.Fatalf("command-intercept template=%#v, want UserPromptSubmit with an empty matcher", template)
		}
	}
	if !found {
		t.Fatal("claudeHookTemplates dropped the command-intercept hook")
	}
}

func TestCodexHookWiringStripsALeftoverRetiredHookInEveryShape(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const leftoverMatcher = "startup|resume|clear"
	canonical := filepath.Join(home, ".local", "bin", "pfm") + " internal compact-nudge"
	oldBinary := filepath.Join(home, ".local", "bin", "cc-fleet") + " internal compact-nudge"
	raw := []byte(fmt.Sprintf(
		`{"hooks":{"SessionStart":[`+
			`{"matcher":%q,"hooks":[{"type":"prompt","command":%q}]},`+
			`{"matcher":%q,"hooks":[{"type":"command","command":%q}]}`+
			`]}}`,
		leftoverMatcher, canonical,
		leftoverMatcher, oldBinary,
	))
	updated, changed, owned, err := updateCodexHooks(fixtureRetiredHooks, raw, home, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("Codex hook wiring did not strip the leftover retired hook")
	}
	resumeUnkill := settingsHookKey{
		Event:   "SessionStart",
		Matcher: "resume",
		Command: filepath.Join(home, ".local", "bin", "pfm") + " internal resume-unkill",
	}
	want := settingsHookCounts{resumeUnkill: 1}
	for _, hook := range codexEventHooks(home) {
		want[settingsHookKey{Event: hook.Event, Matcher: hook.Matcher, Command: hook.Command}] = 1
	}
	if !reflect.DeepEqual(owned, want) {
		t.Fatalf(
			"Codex hook ownership=%#v, want resume-unkill and the event handlers owned once: %#v",
			owned,
			want,
		)
	}
	if got := hookCommandCount(t, string(updated), "SessionStart", canonical); got != 0 {
		t.Fatalf("pfm retired hook count=%d, want zero:\n%s", got, updated)
	}
	if got := hookCommandCount(t, string(updated), "SessionStart", oldBinary); got != 0 {
		t.Fatalf("old-binary retired hook count=%d, want zero:\n%s", got, updated)
	}
	if strings.Contains(string(updated), leftoverMatcher) {
		t.Fatalf("a retired hook's matcher entry survived with nothing left to hold: %s", updated)
	}
	if got := hookCommandCount(t, string(updated), "SessionStart", resumeUnkill.Command); got != 1 {
		t.Fatalf("resume-unkill handler count=%d, want exactly one:\n%s", got, updated)
	}

	// Idempotent: a second pass over the already-converged file changes
	// nothing further.
	again, changedAgain, _, err := updateCodexHooks(fixtureRetiredHooks, updated, home, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changedAgain {
		t.Fatalf("a converged Codex hooks file was rewritten again:\n%s", again)
	}
}

// TestUpdateCodexHooksStripsARetiredHookCarryingArguments: a retired handler
// an older pfm wrote with trailing arguments is stripped, its ownership
// dropped, and doctor names it by its retired name, not as unknown.
func TestUpdateCodexHooksStripsARetiredHookCarryingArguments(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	pfmBinary := filepath.Join(home, ".local", "bin", "pfm")
	former := settingsHookKey{
		Event: "PreToolUse", Matcher: "Bash", Command: pfmBinary + " internal engine-guard --engine codex",
	}
	lists := fixtureRetiredHooks
	lists.HookCommands = append(slices.Clone(lists.HookCommands),
		retired.HookCommand{Name: "engine-guard", Subcommand: "internal engine-guard"})
	if row, stale := staleHookResult(lists, hookTargetCodex, "hooks.json", former, pfmBinary); !stale ||
		row.Hook.Name != "engine-guard" {
		t.Fatalf("doctor row=%+v stale=%v, want it named engine-guard", row, stale)
	}
	raw := fmt.Appendf(nil,
		`{"hooks":{"PreToolUse":[{"matcher":%q,"hooks":[{"type":"command","command":%q,"timeout":10}]}]}}`,
		former.Matcher, former.Command)
	updated, changed, owned, err := updateCodexHooks(lists, raw, home, false, settingsHookCounts{former: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !changed || strings.Contains(string(updated), "engine-guard") {
		t.Fatalf("changed=%v, want the retired handler gone:\n%s", changed, updated)
	}
	if owned[former] != 0 {
		t.Fatalf("ownership=%#v, still holds the retired handler", owned)
	}
}

func TestClaudeHookTemplatesIncludesExitIntercept(t *testing.T) {
	t.Parallel()
	home := filepath.Join("neutral", "home")
	templates := claudeHookTemplates(home)

	if got := commandByName(templates, "exit-intercept"); got != home+"/.local/bin/pfm internal exit-intercept" {
		t.Fatalf("exit-intercept command=%q", got)
	}

	foundIntercept := false
	for _, template := range templates {
		if template.Name == "exit-intercept" {
			foundIntercept = true
			if template.Event != "UserPromptSubmit" || template.Matcher != "" {
				t.Fatalf("exit-intercept template=%#v, want UserPromptSubmit with an empty matcher", template)
			}
		}
	}
	if !foundIntercept {
		t.Fatal("claudeHookTemplates dropped the exit-intercept hook")
	}
}

func TestClaudeHookTemplatesIncludesResumeUnkill(t *testing.T) {
	t.Parallel()
	home := filepath.Join("neutral", "home")
	found := 0
	for _, template := range claudeHookTemplates(home) {
		if template.Name != "resume-unkill" {
			continue
		}
		found++
		if template.Event != "SessionStart" || template.Matcher != "resume" || template.Async ||
			template.Command != home+"/.local/bin/pfm internal resume-unkill" {
			t.Fatalf("resume-unkill template=%#v, want SessionStart, matcher resume, not async, "+
				"pfm internal resume-unkill", template)
		}
	}
	if found != 1 {
		t.Fatalf("resume-unkill templates=%d, want exactly 1 among the expected hooks", found)
	}
}

func commandByName(hooks []ExpectedHook, name string) string {
	for _, hook := range hooks {
		if hook.Name == name {
			return hook.Command
		}
	}
	panic("installer expected hook is missing: " + name)
}
