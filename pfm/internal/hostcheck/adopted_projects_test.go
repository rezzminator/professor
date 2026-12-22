package hostcheck

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/installer"
)

func TestAdoptedProjectsWarnsOnAMissingListAndSkipsWhatItCouldNotRead(t *testing.T) {
	env := fixtureEnv(t)
	home, err := filepath.EvalSymlinks(env.Home)
	if err != nil {
		t.Fatal(err)
	}
	env.Home = home
	project := filepath.Join(home, "code", "alpha")
	if err := os.MkdirAll(filepath.Join(project, ".professor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".professor", "manifest.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rule := installer.AdoptedProjectsRulePath(env.Store)

	env.AdoptedProjects = installer.AdoptedProjectsInput{ChatCwds: []string{project}}
	rows, err := adoptedProjectsRule(env)
	if err != nil {
		t.Fatal(err)
	}
	assertRows(t, rows, Row{
		Warn, checkAdoptedProjects, rule,
		"MISSING: the adopted-projects list differs from this host's 1 project(s)", "pfm install --yes",
	})

	env.AdoptedProjects = installer.AdoptedProjectsInput{}
	rows, err = adoptedProjectsRule(env)
	if err != nil {
		t.Fatal(err)
	}
	assertRows(t, rows)

	unread := filepath.Join(home, "unread")
	loop := filepath.Join(unread, ".professor", "baseline.json")
	if err := os.MkdirAll(filepath.Dir(loop), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	env.AdoptedProjects = installer.AdoptedProjectsInput{ChatCwds: []string{unread}}
	rows, err = adoptedProjectsRule(env)
	if err != nil {
		t.Fatal(err)
	}
	_, loopErr := os.Stat(loop)
	assertRows(t, rows, Row{
		Skipped, checkAdoptedProjects, rule, "in sync where checked; not checked: inspect " + loop + ": " +
			loopErr.Error(), "make it readable, then rerun pfm doctor",
	})

	env.AdoptedProjects = installer.AdoptedProjectsInput{IndexErr: errors.New("database locked")}
	rows, err = adoptedProjectsRule(env)
	if err != nil {
		t.Fatal(err)
	}
	assertRows(t, rows, Row{
		Skipped, checkAdoptedProjects, rule,
		"not checked: chat index unreadable: database locked", "make it readable, then rerun pfm doctor",
	})
}
