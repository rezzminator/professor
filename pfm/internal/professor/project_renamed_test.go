package professor

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
)

// TestRenamedTestingManualNamesTheAdoptersOwnRule: the testing manual template
// moved from a command to a rule the adopter holds under its own name, so each
// pinned copy reads MOVED with a target derived from that copy's name, and the
// successor is no separate NEW row.
func TestRenamedTestingManualNamesTheAdoptersOwnRule(t *testing.T) {
	const (
		old       = "project/commands/per-project/testing-manual.md"
		successor = "project/rules/per-project/testing.md"
	)
	type moved struct {
		Status     string `json:"status"`
		Local      string `json:"local"`
		Template   string `json:"template"`
		MovedTo    string `json:"movedTo"`
		MovedLocal string `json:"movedLocal"`
	}
	for _, row := range []struct{ name, root, local, want string }{
		{"per-project manual", ".acme", ".claude/commands/api-testing-manual.md", ".claude/rules/api-testing.md"},
		{"single manual", ".acme", ".claude/commands/testing-manual.md", ".claude/rules/acme-testing.md"},
		{"manual in its own folder", "acme", ".claude/commands/web/testing-manual.md", ".claude/rules/web-testing.md"},
		{
			"old per-project folder", "acme", ".claude/commands/per-project/testing-manual.md",
			".claude/rules/acme-testing.md",
		},
		{"flight worktree", "acme/.worktrees/fix", ".claude/commands/testing-manual.md", ".claude/rules/acme-testing.md"},
		{"own file name", "acme", ".claude/commands/db-tests.md", ".claude/rules/db-tests-testing.md"},
		{"already moved", "acme", ".claude/rules/db-testing.md", ".claude/rules/db-testing.md"},
	} {
		t.Run(row.name, func(t *testing.T) {
			store := newGitScaffoldStore(t)
			writeFile(t, filepath.Join(store, "templates", filepath.FromSlash(successor)), "# testing\n")
			runStoreGit(t, "-C", store, "add", "-A")
			runStoreGit(t, "-C", store, "commit", "-qm", "testing rule")
			project := filepath.Join(t.TempDir(), filepath.FromSlash(row.root))
			writeFile(t, filepath.Join(project, filepath.FromSlash(row.local)), "# my manual\n")
			manifest, err := json.Marshal(map[string]any{"interview": map[string]string{"blueprint_clone_path": store}})
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(project, ".professor", "manifest.json"), string(manifest))
			pin := FilePin{Template: old, TemplateHash: "sha256:old", PinnedSHA: "0123abc", PinnedAt: "2026-09-01"}
			if err := Save(
				project,
				Baseline{Version: BaselineVersion, Files: map[string]FilePin{row.local: pin}},
			); err != nil {
				t.Fatal(err)
			}

			var stdout bytes.Buffer
			RunProjectUpdates(project, t.TempDir(), true, &stdout, nil)

			var report struct {
				Items []moved `json:"items"`
			}
			if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
				t.Fatalf("report is not JSON: %v\n%s", err, stdout.String())
			}
			var got []moved
			for _, item := range report.Items {
				if item.Template == old || item.Template == successor {
					got = append(got, item)
				}
			}
			want := []moved{{"MOVED", row.local, old, successor, row.want}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("testing manual rows = %+v, want %+v", got, want)
			}

			verbs := "keep your file, move it to " + row.want + ", then pfm update pin --template " + successor +
				" " + row.want + " and pfm update drop " + row.local
			if row.want == row.local {
				verbs = "your file is already there: pfm update pin --template " + successor + " " + row.want
			}
			line := "    " + row.local + "   " + old + " — moved upstream to " + successor + " (" + row.want + "): " +
				verbs + "\n"
			var printed bytes.Buffer
			writeProjectMovedRow(&printed, projectReportItem{
				Local: row.local, Template: old,
				projectMove: projectMove{MovedTo: successor, MovedLocal: row.want},
			})
			if printed.String() != line {
				t.Errorf("printed row = %q, want %q", printed.String(), line)
			}
		})
	}
}
