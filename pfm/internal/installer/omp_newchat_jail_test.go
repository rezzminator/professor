//go:build jail

package installer

// What `/handoff` reads, stores and opens a chat with is the subject: a real Node runs professor-newchat.ts.

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOMPHandoffCarriesTheWorkOver runs testdata/omp-newchat.test.mjs against an omp home installed from this clone,
// so a plugin that no longer exports what /handoff imports fails here.
func TestOMPHandoffCarriesTheWorkOver(t *testing.T) {
	clone, err := filepath.Abs(filepath.Join("..", "..", ".."))
	must(t, err)
	hooks, err := filepath.Abs(filepath.Join("testdata", "ts-resolve.mjs"))
	must(t, err)
	root := t.TempDir()
	home := filepath.Join(root, "agent")
	must(t, os.MkdirAll(home, 0o700))
	var said bytes.Buffer
	e := &engine{apply: true, options: Options{
		Mode: ModeApply, Home: root, SourceRepo: clone, OMPHomes: []string{home}, Stdout: &said,
		ProcessRunner: &ompSettingsRunner{home: home, values: map[string]any{}},
	}}
	if err := e.wireOMPUI(t.Context()); err != nil {
		t.Fatalf("install into a new omp home: %v\n%s", err, said.String())
	}
	extensions := filepath.Join(home, "extensions")
	if _, err := os.Stat(filepath.Join(extensions, ompHandoffLoader)); err != nil {
		t.Fatalf("no handoff compaction was staged: %v\n%s", err, said.String())
	}
	command := exec.CommandContext(t.Context(), "node", "--experimental-strip-types", "--import", hooks, "--test",
		filepath.Join("testdata", "omp-newchat.test.mjs"))
	command.Env = append(os.Environ(), "OMP_ASSETS="+extensions, "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}
