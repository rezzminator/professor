//go:build jail

package installer

// What `/handoff` reads, stores and opens a chat with is the subject: a real Node runs professor-newchat.ts.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOMPHandoffCarriesTheWorkOver runs testdata/omp-newchat.test.mjs against the asset.
func TestOMPHandoffCarriesTheWorkOver(t *testing.T) {
	assets, err := filepath.Abs(filepath.Join("assets", "omp"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "node", "--experimental-strip-types", "--test",
		filepath.Join("testdata", "omp-newchat.test.mjs"))
	command.Env = append(os.Environ(), "OMP_ASSETS="+assets, "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}
