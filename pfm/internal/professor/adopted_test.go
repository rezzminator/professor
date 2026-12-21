package professor

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeAdoptedMarker(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIsAdoptedNeedsABaselineOrManifestFile(t *testing.T) {
	for _, test := range []struct {
		name, marker string
		directory    bool
		want         bool
	}{
		{"baseline", ".professor/baseline.json", false, true},
		{"manifest", ".professor/manifest.json", false, true},
		{"saved research only", ".professor/RR/report.md", false, false},
		{"manifest is a directory", ".professor/manifest.json", true, false},
		{"no .professor", "", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			switch {
			case test.directory:
				if err := os.MkdirAll(filepath.Join(dir, test.marker), 0o755); err != nil {
					t.Fatal(err)
				}
			case test.marker != "":
				writeAdoptedMarker(t, filepath.Join(dir, test.marker))
			}
			got, err := IsAdopted(dir)
			if err != nil || got != test.want {
				t.Fatalf("IsAdopted(%s) = %v, %v; want %v, nil", dir, got, err, test.want)
			}
		})
	}
}

// One host's layout: chats ran in a project, its flight worktree, a nested
// copy, the clone, home and gone directories; a search directory holds one
// more project, a research-only folder and a backup.
func TestAdoptedProjectsListsEachAdoptedRootOnce(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	code := filepath.Join(home, "code")
	alpha := filepath.Join(code, "alpha")
	beta := filepath.Join(code, "beta")
	clone := filepath.Join(home, "professor-clone")
	for _, marker := range []string{
		filepath.Join(alpha, ".professor", "baseline.json"),
		filepath.Join(alpha, ".worktrees", "flight", ".professor", "baseline.json"),
		filepath.Join(alpha, "vendor", "copy", ".professor", "manifest.json"),
		filepath.Join(beta, ".professor", "manifest.json"),
		filepath.Join(code, "research", ".professor", "RR", "report.md"),
		filepath.Join(code, "alpha-backup", ".professor", "baseline.json"),
		filepath.Join(clone, ".professor", "manifest.json"),
		filepath.Join(home, ".professor", "manifest.json"),
	} {
		writeAdoptedMarker(t, marker)
	}
	if err := os.MkdirAll(filepath.Join(alpha, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	candidates := []string{
		filepath.Join(alpha, "src"),
		filepath.Join(alpha, ".worktrees", "flight"),
		filepath.Join(alpha, "vendor", "copy"),
		clone,
		home,
		filepath.Join(code, "gone"),
		"relative/dir",
		"",
	}
	got, err := AdoptedProjects(home, candidates, []string{code, filepath.Join(home, "absent")}, []string{clone})
	if err != nil {
		t.Fatal(err)
	}
	want := []Adopted{{Name: "alpha", Root: alpha}, {Name: "beta", Root: beta}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AdoptedProjects =\n%+v\nwant\n%+v", got, want)
	}
	// A chat only inside the nested copy names the project holding it.
	got, err = AdoptedProjects(home, []string{filepath.Join(alpha, "vendor", "copy")}, nil, []string{clone})
	if want := []Adopted{{Name: "alpha", Root: alpha}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("nested-copy AdoptedProjects = %+v, %v; want %+v, nil", got, err, want)
	}
}

// Home's own name is never judged a backup, and a search directory's symlink
// to a project lists the project's real root.
func TestAdoptedProjectsUnderABackupNamedHomeAndThroughASymlink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "jbackup")
	alpha, elsewhere := filepath.Join(home, "code", "alpha"), filepath.Join(base, "elsewhere", "beta")
	writeAdoptedMarker(t, filepath.Join(alpha, ".professor", "baseline.json"))
	writeAdoptedMarker(t, filepath.Join(elsewhere, ".professor", "baseline.json"))
	links := filepath.Join(home, "links")
	if err := os.MkdirAll(links, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(links, "beta")); err != nil {
		t.Fatal(err)
	}
	got, err := AdoptedProjects(home, []string{alpha}, []string{links}, nil)
	want := []Adopted{{Name: "beta", Root: elsewhere}, {Name: "alpha", Root: alpha}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("AdoptedProjects = %+v, %v; want %+v, nil", got, err, want)
	}
}
