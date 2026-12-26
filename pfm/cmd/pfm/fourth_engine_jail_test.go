//go:build jail

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/doctor"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sky"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/theme"
)

// Jail: the proof re-executes the test binary so the engine it registers cannot leak into other tests.
func TestFourthEngineNeedsOnlyItsOwnPackage(t *testing.T) {
	if os.Getenv(fourthEngineHelper) != "1" {
		t.Parallel()
		command := exec.Command(os.Args[0], "-test.run=^TestFourthEngineNeedsOnlyItsOwnPackage$")
		command.Env = append(os.Environ(), fourthEngineHelper+"=1")
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("fourth-engine proof failed: %v\n%s", err, output)
		}
		return
	}

	id := pfmengine.ID("zz")
	pfmengine.Register(pfmengine.Descriptor{
		ID: id, Name: "Zed", Short: "Zed", LongName: "zed", Binary: "zed",
		SocketPrefix: "zz-", RootEnv: "PFM_ZZ_ROOT",
		DefaultRoots: func(home string) []string { return []string{filepath.Join(home, ".zed")} },
	})
	index.RegisterSource(id, fourthSource{})
	spawn.RegisterLauncher(id)
	gather.RegisterMatcher(id, fourthMatcher{})
	stats.RegisterUsageSource(id, fourthUsageSource{})
	action.RegisterPlanner(id, fourthPlanner{})

	parsed, err := pfmengine.Parse("zed")
	if err != nil || parsed != id {
		t.Fatalf("Parse(zed)=(%q,%v), want (%q,nil)", parsed, err, id)
	}
	if parsed, ok := pfmengine.FromSocket("zz-1"); !ok || parsed != id {
		t.Fatalf("FromSocket(zz-1)=(%q,%v), want (%q,true)", parsed, ok, id)
	}

	home := t.TempDir()
	root := filepath.Join(home, "zed-sessions")
	t.Setenv("PFM_HOME", home)
	t.Setenv("PFM_ZZ_ROOT", root)
	resolved, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if got := resolved.Roots[id]; len(got) != 1 || got[0] != root {
		t.Fatalf("Roots[zz]=%v, want [%s]", got, root)
	}

	configPath := filepath.Join(t.TempDir(), "config.json")
	content := []byte(`{"version":2,"accounts":[],"ask":{"engine":"zed","zed":{"model":"m"}}}`)
	if err := os.WriteFile(configPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	machine, err := pfmconfig.Load(configPath, home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if machine.Ask.Engine != id || machine.Ask.PrefsFor(id).Model != "m" {
		t.Fatalf("decoded ask config=%#v", machine.Ask)
	}

	var doctorOutput strings.Builder
	if warnings := doctor.PrintEngineCapabilities(
		&doctorOutput,
		doctor.Dependencies{ExpectedEngineCapabilities: expectedEngineCapabilities},
	); warnings != 0 {
		t.Fatalf("doctor warnings=%d row=%q", warnings, doctorOutput.String())
	}
	if !strings.Contains(doctorOutput.String(), "zz=index,launcher,matcher,usage,headless") {
		t.Fatalf("doctor row omitted fourth engine: %q", doctorOutput.String())
	}

	stars := strings.Split(sky.SnapshotCounts(map[pfmengine.ID]int{id: 1}), " ")
	if star := stars[len(stars)-1]; len(stars) != 3 || star == "" || star == stars[0] {
		t.Fatalf("fourth engine star %q, want one of its own beside the empty fleets %q", star, stars)
	}
	palette := theme.Load("default")
	if palette.EngineRow[id] == "" || palette.StatsEngine[id] == "" {
		t.Fatalf(
			"fourth engine has no theme fallback: rows=%q stats=%q",
			palette.EngineRow[id],
			palette.StatsEngine[id],
		)
	}
}
