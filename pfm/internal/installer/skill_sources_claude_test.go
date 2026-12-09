package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// TestSourceFetchedSkillsWithheldFromClaudeForAnEnabledPlugin pins the
// withholding round trip: a skill an enabled Claude plugin of its name
// replaces loses pfm's link in every Claude config dir the ledger records and
// gets none in the install's own, keeps ~/.agents/skills, leaves an
// operator's real directory in place as a reported conflict, and links into
// Claude again once the plugin leaves the enabled set.
func TestSourceFetchedSkillsWithheldFromClaudeForAnEnabledPlugin(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	base := t.TempDir()
	repos := map[string]string{}
	for _, name := range []string{"hearth", "kiln"} {
		repos[name] = "file://" + skillFixtureRepo(t, filepath.Join(base, name), map[string]string{"SKILL.md": "# x\n"})
	}
	writeSkillRegistry(t, home, skillRegistryJSON(repos))
	// The plugin-enabled installs run on the Claude store, where the plugin step
	// is one named skip: this test's subject is the skill links alone.
	old, current := filepath.Join(home, "old"), ClaudeStore(home)
	storeRoot := skillStoreRoot(home)
	hearth, kiln := filepath.Join(storeRoot, "hearth"), filepath.Join(storeRoot, "kiln")
	enabled := func(options *Options) {
		options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "hearth@fixture-market"}, {ID: "other"}}
	}

	runSkillInstall(t, home, ModeApply, func(options *Options) { options.ConfigDir = old })
	assertLink(t, filepath.Join(old, "skills", "hearth"), hearth)

	output := runSkillInstall(t, home, ModeApply, enabled)
	retired := "retire " + filepath.Join(old, "skills", "hearth") +
		" (source-fetched skill hearth withheld from Claude: plugin hearth is enabled)"
	if !strings.Contains(output, retired) {
		t.Fatalf("output lacks %q:\n%s", retired, output)
	}
	requireNoPath(t, filepath.Join(old, "skills", "hearth"), "a withheld skill's earlier Claude link survived")
	requireNoPath(t, filepath.Join(current, "skills", "hearth"), "a withheld skill was linked into Claude")
	assertLink(t, filepath.Join(home, ".agents", "skills", "hearth"), hearth)
	assertLink(t, filepath.Join(current, "skills", "kiln"), kiln)
	assertLink(t, filepath.Join(old, "skills", "kiln"), kiln)

	own := filepath.Join(current, "skills", "hearth")
	writeFixture(t, filepath.Join(own, "SKILL.md"), "# hand-made\n")
	output = runSkillInstall(t, home, ModeApply, enabled)
	conflict := "CONFLICT " + own + ": a real directory, not ours; preserved " +
		"(withheld from Claude: plugin hearth is enabled, so Claude reads no skill of that name; remove it)"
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

// TestInspectSkillSourcesWithheldFromClaude pins doctor's rows for a skill an
// enabled plugin withholds: pfm's Claude link still there is an ORPHAN
// failure, the link install leaves (~/.agents/skills alone) is linked, never
// MISSING, and an operator's directory under the name is a CONFLICT.
func TestInspectSkillSourcesWithheldFromClaude(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	repo := skillFixtureRepo(t, filepath.Join(t.TempDir(), "hearth"), map[string]string{"SKILL.md": "# x\n"})
	writeSkillRegistry(t, home, skillRegistryJSON(map[string]string{"hearth": "file://" + repo}))
	plugins := []pfmconfig.ClaudePlugin{{ID: "hearth"}}
	store := filepath.Join(skillStoreRoot(home), "hearth")
	claude := filepath.Join(home, ".claude", "skills", "hearth")
	runSkillInstall(t, home, ModeApply)

	inspect := func() SkillSourceStatus {
		t.Helper()
		statuses := InspectSkillSources(home, false, plugins)
		if len(statuses) != 1 {
			t.Fatalf("statuses = %+v, want the one hearth row", statuses)
		}
		return statuses[0]
	}
	row := inspect()
	want := "name=hearth store=" + store + " state=ORPHAN orphan=" + claude + ` hint="run pfm install --yes"`
	if got := row.Describe(); got != want {
		t.Fatalf("leftover row = %s\nwant %s", got, want)
	}
	var report strings.Builder
	if warnings, failures := ReportSkillSources(&report, home, false, plugins); warnings != 0 || failures != 1 {
		t.Fatalf("warnings=%d failures=%d, want 0 and 1 (the orphan)\n%s", warnings, failures, report.String())
	}

	runSkillInstall(t, home, ModeApply, func(options *Options) { options.ClaudePlugins = plugins })
	wantWithheld := "name=hearth store=" + store + ` state=linked note="withheld from Claude: plugin hearth is enabled"`
	if got := inspect().Describe(); got != wantWithheld {
		t.Fatalf("withheld row = %s\nwant %s", got, wantWithheld)
	}

	writeFixture(t, filepath.Join(claude, "SKILL.md"), "# hand-made\n")
	if row := inspect(); row.State != SkillSourceConflict || len(row.Conflicts) != 1 || row.Conflicts[0] != claude {
		t.Fatalf("an operator's directory under a withheld name: %+v, want CONFLICT naming %s", row, claude)
	}
}
