package installer

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// writeClaudePluginState records plugin id in configDir as Claude Code does:
// an install record whose installPath exists, and settings.json's
// enabledPlugins entry set to enabled.
func writeClaudePluginState(t *testing.T, configDir, id string, enabled bool) {
	t.Helper()
	installPath := filepath.Join(configDir, "plugins", "cache", id)
	if err := os.MkdirAll(installPath, 0o755); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(map[string]any{"plugins": map[string]any{
		id: []map[string]string{{"scope": "user", "installPath": installPath}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(configDir, "plugins", "installed_plugins.json"), string(record))
	settings, err := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{id: enabled}})
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(configDir, "settings.json"), string(settings))
}

// TestSourceFetchedSkillsWithheldFromClaudeForAnEnabledPlugin pins the
// withholding round trip on a no-roster host, where the plugin step skips: a
// listed plugin never installed, or installed but disabled, leaves the skill
// linked; one installed and enabled in a Claude config dir withholds it from
// that dir alone (pfm's link retired, none made), ~/.agents/skills kept, an
// operator's real directory left in place as a reported conflict; and the
// skill links into Claude again once the plugin leaves the list.
func TestSourceFetchedSkillsWithheldFromClaudeForAnEnabledPlugin(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	base := t.TempDir()
	repos := map[string]string{}
	for _, name := range []string{"hearth", "kiln"} {
		repos[name] = "file://" + skillFixtureRepo(t, filepath.Join(base, name), map[string]string{"SKILL.md": "# x\n"})
	}
	writeSkillRegistry(t, home, skillRegistryJSON(repos))
	old, current := filepath.Join(home, "old"), ClaudeStore(home)
	storeRoot := skillStoreRoot(home)
	hearth, kiln := filepath.Join(storeRoot, "hearth"), filepath.Join(storeRoot, "kiln")
	const id = "hearth@fixture-market"
	listed := func(options *Options) {
		options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: id}, {ID: "other"}}
	}

	runSkillInstall(t, home, ModeApply, func(options *Options) { options.ConfigDir = old })
	assertLink(t, filepath.Join(old, "skills", "hearth"), hearth)

	output := runSkillInstall(t, home, ModeApply, listed)
	if !strings.Contains(output, "claude plugins: not run — no account roster") {
		t.Fatalf("output lacks the plugin step's skip:\n%s", output)
	}
	assertLink(t, filepath.Join(old, "skills", "hearth"), hearth)
	assertLink(t, filepath.Join(current, "skills", "hearth"), hearth)
	if strings.Contains(output, "withheld from Claude") {
		t.Fatalf("a listed plugin never installed withheld the skill:\n%s", output)
	}

	writeClaudePluginState(t, old, id, true)
	writeClaudePluginState(t, current, id, false)
	output = runSkillInstall(t, home, ModeApply, listed)
	retired := "retire " + filepath.Join(old, "skills", "hearth") +
		" (source-fetched skill hearth withheld from Claude: plugin " + id + " is installed and enabled in " + old + ")"
	if !strings.Contains(output, retired) {
		t.Fatalf("output lacks %q:\n%s", retired, output)
	}
	requireNoPath(t, filepath.Join(old, "skills", "hearth"), "a withheld skill's earlier Claude link survived")
	assertLink(t, filepath.Join(current, "skills", "hearth"), hearth)
	assertLink(t, filepath.Join(home, ".agents", "skills", "hearth"), hearth)
	assertLink(t, filepath.Join(current, "skills", "kiln"), kiln)
	assertLink(t, filepath.Join(old, "skills", "kiln"), kiln)

	writeClaudePluginState(t, current, id, true)
	note := "withheld from Claude: plugin " + id + " is installed and enabled in " + current
	output = runSkillInstall(t, home, ModeApply, listed)
	withheld := "skill hearth " + note + "; not linked into " + filepath.Join(current, "skills")
	if !strings.Contains(output, withheld) {
		t.Fatalf("output lacks %q:\n%s", withheld, output)
	}
	requireNoPath(t, filepath.Join(current, "skills", "hearth"), "a withheld skill was linked into Claude")
	assertLink(t, filepath.Join(home, ".agents", "skills", "hearth"), hearth)

	own := filepath.Join(current, "skills", "hearth")
	writeFixture(t, filepath.Join(own, "SKILL.md"), "# hand-made\n")
	output = runSkillInstall(t, home, ModeApply, listed)
	conflict := "CONFLICT " + own + ": a real directory, not ours; preserved (" +
		note + ", so Claude reads no skill of that name; remove it)"
	if !strings.Contains(output, conflict) {
		t.Fatalf("output lacks %q:\n%s", conflict, output)
	}
	if got := readSkillFile(t, filepath.Join(own, "SKILL.md")); got != "# hand-made\n" {
		t.Fatalf("the operator's directory was rewritten: %q", got)
	}

	if err := os.RemoveAll(own); err != nil {
		t.Fatal(err)
	}
	runSkillInstall(t, home, ModeApply)
	assertLink(t, filepath.Join(current, "skills", "hearth"), hearth)
	assertLink(t, filepath.Join(home, ".agents", "skills", "hearth"), hearth)
}

// pluginInstallGit is skillGit plus a fake claude binary whose plugin install
// records the plugin installed and enabled in its CLAUDE_CONFIG_DIR, as
// Claude Code does; every other claude call succeeds doing nothing.
type pluginInstallGit struct {
	skillGit
	t      *testing.T
	binary string
}

func (runner pluginInstallGit) Run(
	ctx context.Context,
	argv []string,
	options deps.RunOptions,
) (deps.RunResult, error) {
	if argv[0] != runner.binary {
		return runner.skillGit.Run(ctx, argv, options)
	}
	if len(argv) == 5 && argv[1] == "plugin" && argv[2] == "install" {
		for _, entry := range options.Env {
			if dir, ok := strings.CutPrefix(entry, claudeConfigDirEnv+"="); ok {
				writeClaudePluginState(runner.t, dir, argv[3], true)
			}
		}
	}
	return deps.RunResult{}, nil
}

// TestSourceFetchedSkillWithheldByThePluginTheSameInstallEnables pins one
// install's convergence on a roster host: the plugin step installs and enables
// the listed plugin through the primary account, whose plugins/ and
// settings.json are the store's, before the skill step reads that state, so
// the first pfm install --yes links the skill into ~/.agents/skills alone.
func TestSourceFetchedSkillWithheldByThePluginTheSameInstallEnables(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := skillFixtureRepo(t, filepath.Join(t.TempDir(), "hearth"), map[string]string{"SKILL.md": "# x\n"})
	writeSkillRegistry(t, home, skillRegistryJSON(map[string]string{"hearth": "file://" + repo}))
	store := ClaudeStore(home)
	const id = "hearth@fixture-market"
	writeKnownMarketplaces(t, store, "fixture-market")
	binary := filepath.Join(t.TempDir(), "claude-real")
	writeExecutable(t, binary)
	account := pfmconfig.DefaultAccountDir(home, 1)
	output := runSkillInstall(t, home, ModeApply, func(options *Options) {
		options.ConfigDir, options.PrimaryConfigDir = store, account
		options.ClaudeAccounts = []pfmconfig.Account{{ID: 1, ConfigDir: account}}
		options.ClaudeBinary = binary
		options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: id}}
		options.ProcessRunner = pluginInstallGit{t: t, binary: binary}
	})
	withheld := "skill hearth withheld from Claude: plugin " + id + " is installed and enabled in " + store +
		"; not linked into " + filepath.Join(store, "skills")
	if !strings.Contains(output, withheld) {
		t.Fatalf("output lacks %q:\n%s", withheld, output)
	}
	requireNoPath(
		t,
		filepath.Join(store, "skills", "hearth"),
		"the skill was linked beside the plugin this install enabled",
	)
	assertLink(t, filepath.Join(home, ".agents", "skills", "hearth"), filepath.Join(skillStoreRoot(home), "hearth"))
}

// TestInspectSkillSourcesWithheldFromClaude pins doctor's rows for a listed
// plugin's skill: never installed, or installed but disabled, the skill is
// linked with no note; installed and enabled, pfm's Claude link still there is
// an ORPHAN failure, the link install leaves (~/.agents/skills alone) is
// linked with the note naming the state read, never MISSING, and an
// operator's directory under the name is a CONFLICT.
func TestInspectSkillSourcesWithheldFromClaude(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := skillFixtureRepo(t, filepath.Join(t.TempDir(), "hearth"), map[string]string{"SKILL.md": "# x\n"})
	writeSkillRegistry(t, home, skillRegistryJSON(map[string]string{"hearth": "file://" + repo}))
	plugins := []pfmconfig.ClaudePlugin{{ID: "hearth"}}
	store := filepath.Join(skillStoreRoot(home), "hearth")
	configDir := filepath.Join(home, ".claude")
	claude := filepath.Join(configDir, "skills", "hearth")
	runSkillInstall(t, home, ModeApply)

	inspect := func() SkillSourceStatus {
		t.Helper()
		statuses := InspectSkillSources(home, false, plugins)
		if len(statuses) != 1 {
			t.Fatalf("statuses = %+v, want the one hearth row", statuses)
		}
		return statuses[0]
	}
	linked := "name=hearth store=" + store + " state=linked"
	if got := inspect().Describe(); got != linked {
		t.Fatalf("listed, not installed row = %s\nwant %s", got, linked)
	}
	writeClaudePluginState(t, configDir, "hearth", false)
	if got := inspect().Describe(); got != linked {
		t.Fatalf("installed, disabled row = %s\nwant %s", got, linked)
	}

	writeClaudePluginState(t, configDir, "hearth", true)
	want := "name=hearth store=" + store + " state=ORPHAN orphan=" + claude + ` hint="run pfm install --yes"`
	if got := inspect().Describe(); got != want {
		t.Fatalf("leftover row = %s\nwant %s", got, want)
	}
	var report strings.Builder
	if warnings, failures := ReportSkillSources(&report, home, false, plugins); warnings != 0 || failures != 1 {
		t.Fatalf("warnings=%d failures=%d, want 0 and 1 (the orphan)\n%s", warnings, failures, report.String())
	}

	runSkillInstall(t, home, ModeApply, func(options *Options) { options.ClaudePlugins = plugins })
	wantWithheld := linked + ` note="withheld from Claude: plugin hearth is installed and enabled in ` + configDir + `"`
	if got := inspect().Describe(); got != wantWithheld {
		t.Fatalf("withheld row = %s\nwant %s", got, wantWithheld)
	}

	writeFixture(t, filepath.Join(claude, "SKILL.md"), "# hand-made\n")
	if row := inspect(); row.State != SkillSourceConflict || len(row.Conflicts) != 1 || row.Conflicts[0] != claude {
		t.Fatalf("an operator's directory under a withheld name: %+v, want CONFLICT naming %s", row, claude)
	}
}
