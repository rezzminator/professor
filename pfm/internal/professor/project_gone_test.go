package professor

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	deprecatedRuleLocal    = ".claude/rules/git-writes-through-gitter.md"
	deprecatedRuleTemplate = "project/rules/git-writes-through-gitter.md"
	deprecatedRuleNote     = "replaced by the machine-global rule ~/.claude/rules/git-writes-through-gitter.md"
	deprecatedPinnedRow    = "    " + deprecatedRuleLocal + "   " + deprecatedRuleTemplate + " — " + deprecatedRuleNote +
		", so the project loads the rule twice — move any project-only lines into their own rule, delete " +
		deprecatedRuleLocal + ", then pfm update drop " + deprecatedRuleLocal + "\n"
	deprecatedPinOnlyRow = "    " + deprecatedRuleLocal + "   " + deprecatedRuleTemplate + " — " + deprecatedRuleNote +
		"; the file is gone — pfm update drop " + deprecatedRuleLocal + "\n"
	deprecatedUnpinnedAction = deprecatedRuleNote + ", so the project loads the rule twice — move any project-only " +
		"lines into their own rule, then delete " + deprecatedRuleLocal + " (it has no pin)"
	deprecatedUnpinnedRow = "    " + deprecatedRuleLocal + "   " + deprecatedRuleTemplate + " — " +
		deprecatedUnpinnedAction + "\n"
)

// deprecatedRuleFixture is a scaffolded adopter whose store holds no template
// for the rule that moved machine-global; pin adds its old pin to the
// baseline, onDisk writes the project's copy ("file", "symlink" or "").
func deprecatedRuleFixture(t *testing.T, pin bool, onDisk string) string {
	t.Helper()
	store := newScaffoldFixtureStore(t)
	project := t.TempDir()
	if _, err := Scaffold(store, project, false, io.Discard); err != nil {
		t.Fatalf("Scaffold() err = %v", err)
	}
	manifest, err := json.Marshal(map[string]any{"interview": map[string]string{"blueprint_clone_path": store}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".professor", "manifest.json"), manifest, 0o600); err != nil {
		t.Fatal(err)
	}
	if pin {
		baseline, err := Load(project)
		if err != nil {
			t.Fatal(err)
		}
		baseline.Files[deprecatedRuleLocal] = FilePin{Template: deprecatedRuleTemplate, TemplateHash: "old"}
		if err := Save(project, baseline); err != nil {
			t.Fatal(err)
		}
	}
	writeDeprecatedRuleCopy(t, project, onDisk)
	return project
}

func writeDeprecatedRuleCopy(t *testing.T, root, onDisk string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(deprecatedRuleLocal))
	if onDisk == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if onDisk == "symlink" {
		if err := os.Symlink(filepath.Join(root, "absent-target.md"), path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, []byte("# a project copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestProjectUpdatesReportsADeprecatedRuleCopy: a project's copy of a rule
// that now ships machine-global reads DEPRECATED — pinned or not, a symlink
// too, and a pin whose file is gone — each row naming the successor and the
// verbs that close it, never GONE-UPSTREAM; with neither file nor pin the
// report is clean.
func TestProjectUpdatesReportsADeprecatedRuleCopy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pin    bool
		onDisk string
		row    string
	}{
		{"pinned copy", true, "file", deprecatedPinnedRow},
		{"pin left after the file went", true, "", deprecatedPinOnlyRow},
		{"unpinned copy", false, "file", deprecatedUnpinnedRow},
		{"unpinned dangling symlink", false, "symlink", deprecatedUnpinnedRow},
		{"no copy and no pin", false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := deprecatedRuleFixture(t, tc.pin, tc.onDisk)
			home := t.TempDir()
			var stdout bytes.Buffer
			code := RunProjectUpdates(project, home, false, &stdout, nil)
			report := stdout.String()
			if tc.row == "" {
				if code != 0 || !strings.Contains(report, "  DEPRECATED    0\n") ||
					!strings.HasSuffix(report, "\nclean\n") {
					t.Fatalf("RunProjectUpdates() code=%d, want 0 clean with DEPRECATED 0:\n%s", code, report)
				}
				return
			}
			if code != 1 {
				t.Fatalf("RunProjectUpdates() code=%d, want 1 (review):\n%s", code, report)
			}
			for _, want := range []string{
				"  GONE-UPSTREAM 0\n",
				"  DEPRECATED    1\n" + tc.row,
				"REVIEW REQUIRED — 1 items; nothing was written.\n",
			} {
				if !strings.Contains(report, want) {
					t.Errorf("report missing %q:\n%s", want, report)
				}
			}
			stdout.Reset()
			if code := RunProjectUpdates(project, home, true, &stdout, nil); code != 1 {
				t.Fatalf("RunProjectUpdates(json) code=%d:\n%s", code, stdout.String())
			}
			var payload struct {
				Items []map[string]any `json:"items"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
				t.Fatalf("decode %s: %v", stdout.String(), err)
			}
			want := map[string]any{
				"status": "DEPRECATED", "local": deprecatedRuleLocal, "template": deprecatedRuleTemplate,
				"replacedBy": "the machine-global rule ~/.claude/rules/git-writes-through-gitter.md",
			}
			if len(payload.Items) != 1 {
				t.Fatalf("JSON items = %v, want one DEPRECATED item", payload.Items)
			}
			for key, value := range want {
				if payload.Items[0][key] != value {
					t.Errorf("JSON item %s = %v, want %v (item %v)",
						key, payload.Items[0][key], value, payload.Items[0])
				}
			}
		})
	}
}

// TestProjectUpdatesReportsADeprecatedWorktreeScript: a pinned copy of the
// worktree script that moved machine-global reads DEPRECATED, its row naming
// the settings file that takes the copy's values; the same file with no pin is
// the project's own script, never a row.
func TestProjectUpdatesReportsADeprecatedWorktreeScript(t *testing.T) {
	const local = ".claude/scripts/worktree.sh"
	project := deprecatedRuleFixture(t, false, "")
	copied := filepath.Join(project, filepath.FromSlash(local))
	if err := errors.Join(
		os.MkdirAll(filepath.Dir(copied), 0o700),
		os.WriteFile(copied, []byte("#!/bin/sh\n"), 0o600),
	); err != nil {
		t.Fatal(err)
	}
	// The report from its DEPRECATED count on, up to the legend every report with an open row ends in.
	report := func() (int, string) {
		var stdout bytes.Buffer
		code := RunProjectUpdates(project, t.TempDir(), false, &stdout, nil)
		_, rows, _ := strings.Cut(stdout.String(), "  LOCAL-DELETED 0\n")
		rows, _, _ = strings.Cut(rows, "  every row ends in a verb;")
		return code, rows
	}
	if code, rows := report(); code != 0 || rows != "  DEPRECATED    0\nclean\n" {
		t.Fatalf("a project's own script: code=%d rows=%q, want clean", code, rows)
	}
	baseline, err := Load(project)
	if err != nil {
		t.Fatal(err)
	}
	baseline.Files[local] = FilePin{Template: "project/scripts/worktree.sh", TemplateHash: "old"}
	if err := Save(project, baseline); err != nil {
		t.Fatal(err)
	}
	want := "  DEPRECATED    1\n    " + local + "   project/scripts/worktree.sh — replaced by the machine-global script" +
		" ~/.claude/scripts/worktree.sh, which reads this project's settings from .claude/scripts/worktree.conf — write the" +
		" copy's values there, a commit proof as its check, a verb of its own as a verb line, and commit it with the deletion," +
		" delete " + local + ", then pfm update drop " + local + "\n"
	if code, rows := report(); code != 1 || rows != want {
		t.Fatalf("a pinned copy: code=%d rows=%q, want %q", code, rows, want)
	}
}

// TestProjectUpdatesWithoutBaselineStillReportsADeprecatedRuleCopy: a
// repository that copied the rule by hand has no baseline, yet its copy at the
// directory the report runs in is named before the unchanged missing-baseline
// failure; with no baseline there is no root to walk up to, so a copy above
// that directory is not its project's, and the home directory, where the
// machine-global link itself lives, is never taken for such a project.
func TestProjectUpdatesWithoutBaselineStillReportsADeprecatedRuleCopy(t *testing.T) {
	failure := "FAILED — " + missingBaselineMessage + "\n"
	for _, tc := range []struct {
		name       string
		copyInHome bool
		copyInRoot bool
		start      string
		want       func(root string) string
	}{
		{"copy at the start", false, true, "", func(root string) string {
			return "professor: " + root + "  no .professor/baseline.json\n  DEPRECATED    1\n" + deprecatedUnpinnedRow + failure
		}},
		{"copy two levels above the start", false, true, "sub/dir", func(string) string { return failure }},
		{"no copy", false, false, "", func(string) string { return failure }},
		{"only the home link, run in home", true, false, "..", func(string) string { return failure }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			root := filepath.Join(home, "project")
			start := filepath.Join(root, filepath.FromSlash(tc.start))
			if err := os.MkdirAll(start, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.copyInHome {
				writeDeprecatedRuleCopy(t, home, "file")
			}
			if tc.copyInRoot {
				writeDeprecatedRuleCopy(t, root, "file")
			}
			var stdout bytes.Buffer
			code := RunProjectUpdates(start, home, false, &stdout, nil)
			if code != 3 || stdout.String() != tc.want(root) {
				t.Fatalf("RunProjectUpdates() code=%d stdout=%q, want 3 and %q", code, stdout.String(), tc.want(root))
			}
		})
	}
}

// TestPrintDoctorWarnsOfADeprecatedRuleCopy: plain doctor's project row counts
// a DEPRECATED row as review; in a repository with no baseline it says
// nothing, and PrintDeprecatedDoctor prints the copy's own project_updates
// warning line, naming root, file and successor, and counts it.
func TestPrintDoctorWarnsOfADeprecatedRuleCopy(t *testing.T) {
	pinned := deprecatedRuleFixture(t, true, "file")
	var output bytes.Buffer
	if warnings := PrintDoctor(&output, pinned, t.TempDir()); warnings != 1 ||
		output.String() != "professor: current 3 · review-required 1\n" {
		t.Fatalf("PrintDoctor() pinned warnings=%d output=%q", warnings, output.String())
	}
	for _, tc := range []struct {
		name     string
		onDisk   string
		warnings int
		want     func(root string) string
	}{
		{"copy without a baseline", "file", 1, func(root string) string {
			return "doctor: warning project_updates root=" + root + " DEPRECATED " + deprecatedRuleLocal + " — " +
				deprecatedUnpinnedAction + "\n"
		}},
		{"nothing without a baseline", "", 0, func(string) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeDeprecatedRuleCopy(t, root, tc.onDisk)
			output.Reset()
			// No baseline: the machine row says nothing and tallies nothing;
			// the copy is a project_updates warning of its own.
			if warnings := PrintDoctor(&output, root, t.TempDir()); warnings != 0 || output.String() != "" {
				t.Fatalf("PrintDoctor() warnings=%d output=%q, want 0 and nothing", warnings, output.String())
			}
			if warnings := PrintDeprecatedDoctor(&output, root, t.TempDir()); warnings != tc.warnings ||
				output.String() != tc.want(root) {
				t.Fatalf("PrintDeprecatedDoctor() warnings=%d output=%q, want %d and %q",
					warnings, output.String(), tc.warnings, tc.want(root))
			}
		})
	}
}

// TestUpdateDropClosesADeprecatedPin: the pin of a template the store no
// longer holds is dropped like any other, and the report ends clean once the
// copy is deleted and its pin dropped.
func TestUpdateDropClosesADeprecatedPin(t *testing.T) {
	project := deprecatedRuleFixture(t, true, "file")
	home := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := RunProjectUpdates(project, home, false, &stdout, nil); code != 1 ||
		!strings.Contains(stdout.String(), "  DEPRECATED    1\n"+deprecatedPinnedRow) {
		t.Fatalf("before drop code=%d stdout=%q", code, stdout.String())
	}
	if err := os.Remove(filepath.Join(project, filepath.FromSlash(deprecatedRuleLocal))); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := runProjectDrop([]string{deprecatedRuleLocal, "--root", project}, &stdout, &stderr); code != 0 ||
		stdout.String() != "dropped 1 pin(s)\n" || stderr.String() != "" {
		t.Fatalf("drop code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := RunProjectUpdates(project, home, false, &stdout, nil); code != 0 ||
		!strings.HasSuffix(stdout.String(), "  DEPRECATED    0\nclean\n") {
		t.Fatalf("after drop code=%d stdout=%q", code, stdout.String())
	}
}
