//go:build jail

package installer

// The lines professor-ui.ts draws are the subject: a real Node runs the extension.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOMPUIShowsTheTimeSinceTheLastRequest runs testdata/omp-ui.test.mjs against the asset.
func TestOMPUIShowsTheTimeSinceTheLastRequest(t *testing.T) {
	asset, err := filepath.Abs(filepath.Join("assets", filepath.FromSlash(ompUIAsset)))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "node", "--experimental-strip-types", "--test",
		filepath.Join("testdata", "omp-ui.test.mjs"))
	command.Env = append(os.Environ(), "OMP_UI="+asset, "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}
