package installer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// tree is every entry under root: its mode and time, and a file's content.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	must(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		entries[path] = info.Mode().String() + " " + info.ModTime().String()
		if info.Mode().IsRegular() {
			content, err := os.ReadFile(path)
			entries[path] += "\n" + string(content)
			return err
		}
		return nil
	}))
	return entries
}

// An install and an uninstall leave omp's home as it is and write no prompt, MCP entry, agent, skill or hook for
// omp anywhere: its account and pfm's launcher in crosschat's own settings are the one thing that names it.
func TestInstallWritesNothingForOMP(t *testing.T) {
	host := newInstallHost(t)
	agent := host.path(".omp", "agent")
	for name, body := range map[string]string{
		"config.yml": "theme: dark\n", "AGENTS.md": "The user's own.\n", "mcp.json": "{}\n",
		filepath.Join("sessions", "-fixture", "2030-01-02T03-04-05-006Z_a.jsonl"): "{}\n",
	} {
		writeFixture(t, filepath.Join(agent, name), body)
	}
	runtime := pfmconfig.Runtime{
		Paths: paths.Values{Home: host.Home, StateDB: host.path("state", "pfm.db")},
		Config: pfmconfig.Config{
			Accounts:    []pfmconfig.Account{{ID: 1, ConfigDir: host.path(".cc", "1")}},
			OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: agent}},
		},
	}
	settings, launcher := host.path("xdg", "crosschat", "settings.json"), host.path("state", "seat-engine-omp")
	wired := func(options *Options) {
		options.Crosschat = CrosschatWiringOf(
			&paths.MapEnv{Values: map[string]string{"XDG_CONFIG_HOME": host.path("xdg")}}, runtime, 1,
		)
		options.OpenCodeConfigPath = OpenCodeConfigPath(host.Home)
	}
	before := tree(t, host.path(".omp"))
	host.mustRun(ModeApply, wired)
	type entry struct {
		Bin     string            `json:"bin"`
		Homes   map[string]string `json:"homes"`
		Default string            `json:"default"`
	}
	got := readJSONFile[struct {
		Engines map[string]entry `json:"engines"`
	}](t, settings).Engines["omp"]
	if want := (entry{Bin: launcher, Homes: map[string]string{"1": agent}, Default: "1"}); !reflect.DeepEqual(
		got,
		want,
	) {
		t.Errorf("crosschat's settings name omp %+v, want %+v", got, want)
	}
	var naming []string
	for path := range tree(t, host.Home) {
		name := strings.ToLower(filepath.Base(path))
		stem, _, _ := strings.Cut(name, ".")
		words := strings.FieldsFunc(stem, func(r rune) bool { return r == '-' || r == '_' })
		if !strings.HasPrefix(path, host.path(".omp")) && slices.Contains(words, "omp") {
			naming = append(naming, path)
		}
	}
	if !slices.Equal(naming, []string{launcher}) {
		t.Errorf("install wrote for omp: %q, want its launcher alone", naming)
	}
	host.mustRun(ModeUninstall, wired)
	if after := tree(t, host.path(".omp")); !reflect.DeepEqual(after, before) {
		t.Errorf("omp's home changed:\n%v\nwas\n%v", after, before)
	}
}

func TestOMPHasNoFleetPrompt(t *testing.T) {
	if _, err := HarnessPrompt(t.TempDir(), pfmengine.OMP); !errors.Is(err, paths.ErrNoFleetPrompt) {
		t.Errorf("HarnessPrompt(omp) error = %v", err)
	}
}
