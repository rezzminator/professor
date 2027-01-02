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
	deprecatedScriptLocal    = ".claude/scripts/worktree.sh"
	deprecatedScriptTemplate = "project/scripts/worktree.sh"
	deprecatedScriptNote     = "replaced by the machine-global script ~/.claude/scripts/worktree.sh"
	deprecatedPinnedRow      = "    " + deprecatedScriptLocal + "   " + deprecatedScriptTemplate + " — " + deprecatedScriptNote +
		", which reads this project's settings from .claude/scripts/worktree.conf — write the copy's values there," +
		" a commit proof as its check, a verb of its own as a verb line, and commit it with the deletion, delete " +
		deprecatedScriptLocal + ", then pfm update drop " + deprecatedScriptLocal + "\n"
	deprecatedPinOnlyRow = "    " + deprecatedScriptLocal + "   " + deprecatedScriptTemplate + " — " + deprecatedScriptNote +
		"; the file is gone — pfm update drop " + deprecatedScriptLocal + "\n"
)

// deprecatedScriptFixture is a scaffolded adopter whose store holds no
// template for the script that moved machine-global; pin adds its old pin to
// the baseline, onDisk writes the project's copy ("file", "symlink" or "").
func deprecatedScriptFixture(t *testing.T, pin bool, onDisk string) string {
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
		baseline.Files[deprecatedScriptLocal] = FilePin{Template: deprecatedScriptTemplate, TemplateHash: "old"}
		if err := Save(project, baseline); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(project, filepath.FromSlash(deprecatedScriptLocal))
	switch onDisk {
	case "symlink":
		err = errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.Symlink(filepath.Join(project, "absent-target.sh"), path))
	case "file":
		err = errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("#!/bin/sh\n"), 0o600))
	}
	if err != nil {
		t.Fatal(err)
	}
	return project
}

// TestProjectUpdatesReportsADeprecatedCopy: a pinned copy of a script that now
// ships machine-global reads DEPRECATED — a dangling symlink too, and a pin
// whose file is gone — each row naming the successor and the verbs that close
// it, never GONE-UPSTREAM; the same file with no pin is the project's own, and
// the report is clean.
func TestProjectUpdatesReportsADeprecatedCopy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pin    bool
		onDisk string
		row    string
	}{
		{"pinned copy", true, "file", deprecatedPinnedRow},
		{"pinned dangling symlink", true, "symlink", deprecatedPinnedRow},
		{"pin left after the file went", true, "", deprecatedPinOnlyRow},
		{"the project's own script", false, "file", ""},
		{"no copy and no pin", false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := deprecatedScriptFixture(t, tc.pin, tc.onDisk)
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
				"status": "DEPRECATED", "local": deprecatedScriptLocal, "template": deprecatedScriptTemplate,
				"replacedBy": "the machine-global script ~/.claude/scripts/worktree.sh",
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

// TestPrintDoctorCountsADeprecatedPinAsReview: plain doctor's project row
// counts a DEPRECATED row as review.
func TestPrintDoctorCountsADeprecatedPinAsReview(t *testing.T) {
	pinned := deprecatedScriptFixture(t, true, "file")
	var output bytes.Buffer
	if warnings := PrintDoctor(&output, pinned, t.TempDir()); warnings != 1 ||
		output.String() != "professor: current 3 · review-required 1\n" {
		t.Fatalf("PrintDoctor() pinned warnings=%d output=%q", warnings, output.String())
	}
}

// TestUpdateDropClosesADeprecatedPin: the pin of a template the store no
// longer holds is dropped like any other, and the report ends clean once the
// copy is deleted and its pin dropped.
func TestUpdateDropClosesADeprecatedPin(t *testing.T) {
	project := deprecatedScriptFixture(t, true, "file")
	home := t.TempDir()
	var stdout, stderr bytes.Buffer
	if code := RunProjectUpdates(project, home, false, &stdout, nil); code != 1 ||
		!strings.Contains(stdout.String(), "  DEPRECATED    1\n"+deprecatedPinnedRow) {
		t.Fatalf("before drop code=%d stdout=%q", code, stdout.String())
	}
	if err := os.Remove(filepath.Join(project, filepath.FromSlash(deprecatedScriptLocal))); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := runProjectDrop([]string{deprecatedScriptLocal, "--root", project}, &stdout, &stderr); code != 0 ||
		stdout.String() != "dropped 1 pin(s)\n" || stderr.String() != "" {
		t.Fatalf("drop code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := RunProjectUpdates(project, home, false, &stdout, nil); code != 0 ||
		!strings.HasSuffix(stdout.String(), "  DEPRECATED    0\nclean\n") {
		t.Fatalf("after drop code=%d stdout=%q", code, stdout.String())
	}
}
