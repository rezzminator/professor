package workbench

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// No door hands omp a workbench's or a project's prompt: a new chat in a workbench is refused, a manifest cannot
// enable omp, and a configured harnessPrompt is named as left out while the envs still ride.
func TestOMPTakesNoPersona(t *testing.T) {
	root, dir := benchFixture(t)
	home := settingsHome(t)
	settings := pfmconfig.PathIn(root)
	writeBenchFile(t, settings, `{"harnessPrompt":{"extend":"team.md"},"envs":{"TEAM_MODE":"strict"}}`)
	writeBenchFile(t, filepath.Join(root, "team.md"), "Team rules.\n")
	envs := map[string]string{"TEAM_MODE": "strict"}

	refused, err := ForLaunch(dir, home, pfmengine.OMP, New)
	if want := "workbench " + dir + ": " + ErrNoPersona.Error() + "; start omp outside it"; !errors.Is(
		err,
		ErrNoPersona,
	) ||
		err.Error() != want ||
		refused.Applies() {
		t.Errorf("a new omp chat in a workbench: %+v, %v", refused, err)
	}
	if resumed, err := ForLaunch(dir, home, pfmengine.OMP, Resume); err != nil || resumed.Applies() {
		t.Errorf("a resumed omp chat in a workbench: %+v, %v", resumed, err)
	}
	got, err := ForLaunch(filepath.Join(root, "src"), home, pfmengine.OMP, New)
	want := Persona{Envs: envs, Warnings: []string{
		"config " + settings + ": harnessPrompt.extend is not applied: " + ErrNoPersona.Error(),
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("omp beside a project prompt = %+v, %v; want %+v", got, err, want)
	}

	writeBenchFile(t, paths.WorkbenchManifest(dir), `{"prompt":"scribe.md","engines":["omp"]}`)
	if bench := LoadBench(dir, root); !errors.Is(bench.Err, ErrNoPersona) {
		t.Errorf("a manifest enabling omp: %v", bench.Err)
	}
}
