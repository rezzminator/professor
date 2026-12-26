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
	writeFile(t, filepath.Join(project, ".professor", "manifest.json"), "{}\n")
	rule := installer.AdoptedProjectsRulePath(env.Store)
	check := func(input installer.AdoptedProjectsInput, want ...Row) {
		t.Helper()
		env.AdoptedProjects = input
		rows, err := adoptedProjectsRule(env)
		if err != nil {
			t.Fatal(err)
		}
		assertRows(t, rows, want...)
	}
	skipped := func(problem string) Row {
		return Row{Skipped, checkAdoptedProjects, rule, problem, "make it readable, then rerun pfm doctor"}
	}

	check(installer.AdoptedProjectsInput{ChatCwds: []string{project}}, warn(checkAdoptedProjects, rule,
		"MISSING: the adopted-projects list differs from this host's 1 project(s)", "pfm install --yes"))
	check(installer.AdoptedProjectsInput{})

	unread := filepath.Join(home, "unread")
	loop := filepath.Join(unread, ".professor", "baseline.json")
	symlink(t, loop, loop)
	_, loopErr := os.Stat(loop)
	check(installer.AdoptedProjectsInput{ChatCwds: []string{unread}},
		skipped("in sync where checked; not checked: inspect "+loop+": "+loopErr.Error()))
	check(installer.AdoptedProjectsInput{IndexErr: errors.New("database locked")},
		skipped("not checked: chat index unreadable: database locked"))
}
