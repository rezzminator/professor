package doctor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestDoctorLedgerFoldsSpellingsAndNamesWhatItCannotInspect: doctor run from
// inside a flight worktree (which carries its own copy of the baseline) and a
// chat recorded under a symlinked spelling both name the one project they
// belong to; a directory or baseline that cannot be inspected for any cause
// but absence (a symlink loop) is an UNREADABLE row counted among the
// projects, never dropped from the list.
func TestDoctorLedgerFoldsSpellingsAndNamesWhatItCannotInspect(t *testing.T) {
	blueprint := newProjectUpdatesStore(t)
	open := scaffoldAdopter(t, blueprint)
	writeProjectUpdatesFixture(t, blueprint, "templates/project/commands/added.md", "# added upstream\n")
	baseline, err := os.ReadFile(filepath.Join(open, ".professor", "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	worktree := filepath.Join(open, ".worktrees", "flight-x")
	writeProjectUpdatesFixture(t, worktree, ".professor/baseline.json", string(baseline))
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(open, alias); err != nil {
		t.Fatal(err)
	}
	looped := t.TempDir()
	if err := os.MkdirAll(filepath.Join(looped, ".professor"), 0o700); err != nil {
		t.Fatal(err)
	}
	loopedBaseline := filepath.Join(looped, ".professor", "baseline.json")
	if err := os.Symlink(loopedBaseline, loopedBaseline); err != nil {
		t.Fatal(err)
	}
	loopedCwd := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink(loopedCwd, loopedCwd); err != nil {
		t.Fatal(err)
	}
	t.Chdir(worktree)

	roots, unreadable := adopterRoots([]string{worktree, alias, open, looped, loopedCwd})
	if len(roots) != 1 || roots[0] != open {
		t.Errorf("roots = %q, want only %q (worktree and symlinked spellings fold into it)", roots, open)
	}
	if len(unreadable) != 2 || !strings.Contains(strings.Join(unreadable, ""), "cwd="+looped+" UNREADABLE: ") ||
		!strings.Contains(strings.Join(unreadable, ""), "cwd="+loopedCwd+" UNREADABLE: ") {
		t.Errorf("unreadable rows = %q, want one for %s and one for %s", unreadable, looped, loopedCwd)
	}

	var stdout bytes.Buffer
	home := stageRetiredLists(t, t.TempDir(), `{}`)
	printOpenProjectsDoctor(context.Background(), &stdout, nil, nil, home, &paths.MapEnv{}, nil)
	if strings.Count(stdout.String(), "root=") != 1 ||
		!strings.Contains(stdout.String(), "root="+open+" unresolved=1 ") {
		t.Errorf("doctor run inside the worktree must name its project once:\n%s", stdout.String())
	}

	// doctor.ignoreProjects naming the project by its symlinked spelling
	// leaves it out of the ledger: one IGNORED row, no report, no warning.
	stdout.Reset()
	warnings := printOpenProjectsDoctor(context.Background(), &stdout, nil, nil, home, &paths.MapEnv{}, []string{alias})
	want := "doctor: project_updates root=" + open + " IGNORED (doctor.ignoreProjects)\n" +
		"doctor: project_updates projects=0 unresolved=0 (every project a chat ran in; pfm doctor --project-updates --root DIR lists the rows)\n"
	if warnings != 0 || stdout.String() != want {
		t.Errorf("ignored project: warnings=%d output=%q, want 0 and %q", warnings, stdout.String(), want)
	}
}
