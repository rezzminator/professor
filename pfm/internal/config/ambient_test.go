package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Unset or blank is "", and a set value comes back Cleaned so a trailing slash never
// makes an otherwise-identical directory compare unequal.
func TestAmbientClaudeConfigDirCleansOrReportsUnset(t *testing.T) {
	want := filepath.Join(t.TempDir(), ".cc", "2")
	for _, row := range [][2]string{{"", ""}, {"  ", ""}, {want + string(filepath.Separator), want}} {
		t.Setenv("CLAUDE_CONFIG_DIR", row[0])
		wantEqual(t, fmt.Sprintf("AmbientClaudeConfigDir() of %q", row[0]), AmbientClaudeConfigDir(), row[1])
	}
}

// markedHome records repo as the source repository of a new home.
func markedHome(t *testing.T, repo string) string {
	t.Helper()
	home := t.TempDir()
	must(t, paths.WriteSourceRepoMarker(home, repo))
	return home
}

// physicalCwd is the current checkout, as the two spellings the guard must see through.
func physicalCwd(t *testing.T) (string, string) {
	t.Helper()
	cwd, err := os.Getwd()
	must(t, err)
	physical, err := filepath.EvalSymlinks(cwd)
	must(t, err)
	return cwd, physical
}

// A test must refuse the current checkout if a marker would point there.
func TestRefuseAmbientConfigHomeFromRefusesCurrentClone(t *testing.T) {
	repo, _ := physicalCwd(t)
	home := markedHome(t, repo)
	env := &paths.MapEnv{Values: map[string]string{}}
	clean := strings.NewReplacer(home, "{home}", repo, "{repo}")
	for _, override := range []string{"", "  "} {
		if override != "" {
			env.Values[paths.EnvConfig] = override
		}
		wantEqual(t, fmt.Sprintf("guard error under override %q", override),
			clean.Replace(fmt.Sprint(RefuseAmbientConfigHomeFrom(env, home))),
			"refusing ambient config in real clone {repo} inside a test: set PFM_CONFIG to a jailed file")
	}
	env.Values[paths.EnvConfig] = filepath.Join(home, "pfm.config.json")
	must(t, RefuseAmbientConfigHomeFrom(env, home))
}

func TestConfigMarkerErrorUnreadable(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvConfig, "")
	mkdir(t, paths.SourceRepoPath(home))
	_, err := Load("", home, nil)
	const marker = "{home}/.local/share/pfm/install/source-repo"
	wantEqual(t, "unreadable marker load", strings.ReplaceAll(fmt.Sprint(err), home, "{home}"),
		"no config path: read source repository marker "+marker+": read "+marker+
			": is a directory — run pfm install from the clone, or set PFM_CONFIG")
	if !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("error %v does not wrap EISDIR", err)
	}
}

func TestRefuseAmbientConfigHomeFromAllowsNoMarkerAndRealHomeOptOut(t *testing.T) {
	home := t.TempDir()
	env := &paths.MapEnv{Values: map[string]string{}}
	must(t, RefuseAmbientConfigHomeFrom(env, home))
	repo, _ := physicalCwd(t)
	must(t, paths.WriteSourceRepoMarker(home, repo))
	env.Values[paths.EnvRealHome] = "1"
	must(t, RefuseAmbientConfigHomeFrom(env, home))
}

func TestRefuseAmbientConfigHomeFromAlias(t *testing.T) {
	_, physical := physicalCwd(t)
	alias := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(filepath.Dir(physical), alias))
	home := markedHome(t, filepath.Join(alias, filepath.Base(physical)))
	if err := RefuseAmbientConfigHomeFrom(&paths.MapEnv{Values: map[string]string{}}, home); err == nil {
		t.Fatal("alias marker allowed ambient config")
	}
}

// MachinePath names the file the runtime pinned, a --config override included, ahead of PFM_CONFIG.
func TestMachinePathFollowsThePin(t *testing.T) {
	home := t.TempDir()
	fromEnv, pinned := filepath.Join(home, "env.json"), filepath.Join(home, "pinned.json")
	t.Setenv(paths.EnvConfig, fromEnv)
	for _, row := range []struct {
		pin  *string
		want string
	}{
		{nil, fromEnv},
		{&pinned, pinned},
		{new(string), ""},
	} {
		restore := func() {}
		if row.pin != nil {
			restore = UseConfigPath(*row.pin)
		}
		got, err := MachinePath(home)
		restore()
		if err != nil || got != row.want {
			t.Errorf("MachinePath = %q, %v; want %q", got, err, row.want)
		}
	}
}
