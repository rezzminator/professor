package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// omp.homes puts accounts beside account 1, omp's own directory: by id, in omp's profile of that number unless a
// home is named, written back as read, and every one a root chats are looked for under.
func TestLoadReadsTheOMPHomes(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	first := filepath.Join(home, ".omp", "agent")
	want := []OMPAccount{
		{ID: 1, Home: first},
		{ID: 2, Home: filepath.Join(home, ".omp", "profiles", "2", "agent")},
		{ID: 3, Home: filepath.Join(home, "other")},
	}
	body := `{"version":2,"omp":{"homes":[{"id":3,"home":"~/other"},{"id":2}]}}`
	got := loadBody(t, home, body)
	wantEqual(t, "accounts", got.OMPAccounts, want)
	wantEqual(t, "binary", got.OMP.Binary, "omp")
	encoded, err := Marshal(got, false)
	must(t, err)
	wantEqual(t, "accounts after a round trip", loadBody(t, home, string(encoded)).OMPAccounts, want)

	runtime := mustLoadRuntime(t, writeConfig(t, body))
	roots := []string{first, want[1].Home, want[2].Home}
	wantEqual(t, "roots", runtime.Paths.Roots[pfmengine.OMP], roots)
	reloaded, err := runtime.Reload()
	must(t, err)
	wantEqual(t, "roots after a reload", reloaded.Paths.Roots[pfmengine.OMP], roots)

	wantEqual(t, "an empty list", len(loadBody(t, home, `{"version":2,"omp":{"homes":[]}}`).OMPAccounts), 0)
	for homes, refusal := range map[string]string{
		`{"id":1}`:                        "id must be 2 or more",
		`{"id":2},{"id":2,"home":"~/x"}`:  "duplicates id 2",
		`{"id":2,"home":"~/.omp/agent/"}`: "home is omp account 1's",
		`{"id":2,"home":"profiles/2"}`:    "must be absolute",
	} {
		_, err := Load(writeConfig(t, `{"version":2,"omp":{"homes":[`+homes+`]}}`), home, nil)
		if !strings.Contains(errText(err), refusal) {
			t.Errorf("%s: %v, want %q", homes, err, refusal)
		}
	}
	if slices.Contains(ompRoots([]string{first + "/"}, want[:1]), first) {
		t.Error("a root spelled with a slash is listed twice")
	}
}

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
