package config

import (
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// An omp agent directory in use, by its login or by its sessions, is one
// account; an absent, empty or misshapen one is none.
func TestDefaultsDiscoversTheOMPAgentDirectory(t *testing.T) {
	for name, tc := range map[string]struct {
		files, directories []string
		want               int
	}{
		"absent":    {},
		"login":     {files: []string{"agent.db"}, want: 1},
		"sessions":  {directories: []string{"sessions"}, want: 1},
		"misshapen": {files: []string{"sessions"}, directories: []string{"agent.db"}},
	} {
		root := filepath.Join(t.TempDir(), "agent")
		t.Setenv(pfmengine.MustLookup(pfmengine.OMP).RootEnv, root)
		for _, file := range tc.files {
			writeFile(t, filepath.Join(root, file), "")
		}
		for _, directory := range tc.directories {
			mkdir(t, filepath.Join(root, directory))
		}
		got := Defaults(filepath.Join(t.TempDir(), "home"), nil)
		account, found := got.OMPAccountByID(1)
		if len(got.OMPAccounts) != tc.want || found != (tc.want == 1) || found && account.Home != root ||
			got.Engines()[pfmengine.OMP] != tc.want {
			t.Errorf("%s: OMPAccounts = %#v, want %d at %s", name, got.OMPAccounts, tc.want, root)
		}
		homes, err := OMPHomes(filepath.Join(t.TempDir(), "home"))
		if err != nil || len(homes) != tc.want || tc.want == 1 && homes[0] != root {
			t.Errorf("%s: OMPHomes = %q (%v), want %d at %s", name, homes, err, tc.want, root)
		}
	}
}

func TestLoadReadsTheOMPBinary(t *testing.T) {
	home := t.TempDir()
	wantEqual(t, "default omp.binary", loadBody(t, home, `{"version":2}`).OMP.Binary, "omp")
	got := loadBody(t, home, `{"version":2,"omp":{"binary":" /opt/omp "},"ask":{"omp":{"model":null}}}`)
	wantEqual(t, "omp.binary", got.OMP.Binary, "/opt/omp")
	wantEqual(t, "omp.binary source", got.Source("omp.binary"), SourceFile)
	wantEqual(t, "ask.omp", got.Ask.PrefsFor(pfmengine.OMP), EnginePrefs{})
	encoded, err := Marshal(got, false)
	must(t, err)
	wantEqual(t, "omp.binary after a round trip", loadBody(t, home, string(encoded)).OMP.Binary, "/opt/omp")
	path := writeConfig(t, `{"version":2,"omp":{"binary":" "}}`)
	if _, err := Load(path, home, nil); errText(err) != "config "+path+": omp.binary must be a non-empty command" {
		t.Errorf("an empty omp.binary: %v", err)
	}
}
