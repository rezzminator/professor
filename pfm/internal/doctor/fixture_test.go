package doctor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// mustValue unwraps a fixture call that cannot be allowed to fail.
func mustValue[T any](result T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		must(t, err)
		return result
	}
}

func mkdir(t *testing.T, directories ...string) {
	t.Helper()
	for _, directory := range directories {
		must(t, os.MkdirAll(directory, 0o700))
	}
}

// writeFile writes content at path, its parents created.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func writeJSON(t *testing.T, path string, document any) {
	t.Helper()
	writeFile(t, path, string(mustValue(json.Marshal(document))(t)))
}

// replaceWithDirectory makes path a directory, so reading it as a file fails.
func replaceWithDirectory(t *testing.T, path string) {
	t.Helper()
	must(t, os.RemoveAll(path))
	mkdir(t, path)
}

// wantDoctor compares a section's whole output and its tally.
func wantDoctor(t *testing.T, out string, tally *doctorTally, want string, warnings, failures int) {
	t.Helper()
	if out != want || tally.warnings != warnings || tally.failures != failures {
		t.Fatalf("got %q tally=%+v\nwant %q warnings=%d failures=%d", out, tally, want, warnings, failures)
	}
}
