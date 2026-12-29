package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// writeFile writes body at path, making its directories.
func writeFile(t testing.TB, path, body string) string {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func mkdir(t testing.TB, dir string) string {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o700))
	return dir
}

func writeConfig(t testing.TB, body string) string {
	t.Helper()
	return writeFile(t, filepath.Join(t.TempDir(), "config.json"), body)
}

// loadBody loads body as the config file of home.
func loadBody(t testing.TB, home, body string) Config {
	t.Helper()
	got, err := Load(writeConfig(t, body), home, nil)
	must(t, err)
	return got
}

// wantEqual compares the value the test names, deeply.
func wantEqual(t testing.TB, name string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", name, got, want)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// vanishedClone records a source repository that does not exist, and returns it.
func vanishedClone(t testing.TB, home string) string {
	t.Helper()
	missing := filepath.Join(home, "missing-clone")
	writeFile(t, paths.SourceRepoPath(home), missing+"\n")
	return missing
}

const vanishedCloneError = "no config path: inspect recorded source repository {home}/missing-clone: " +
	"recorded source repository is unusable: stat {home}/missing-clone: no such file or directory — " +
	"run pfm install from the clone, or set PFM_CONFIG"

// writtenClaude is the claude block Marshal writes for cfg.
func writtenClaude(t testing.TB, cfg Config) map[string]any {
	t.Helper()
	encoded, err := Marshal(cfg, false)
	must(t, err)
	var value struct {
		Claude map[string]any `json:"claude"`
	}
	must(t, json.Unmarshal(encoded, &value))
	return value.Claude
}
