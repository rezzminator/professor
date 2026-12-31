//go:build jail

package installer

// Which rules of a project omp's model gets is the subject: a real Node runs professor-rules.ts.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestOMPRulesReachTheModel runs testdata/omp-rules.test.mjs over the asset and this clone's global rules.
func TestOMPRulesReachTheModel(t *testing.T) {
	command := exec.CommandContext(t.Context(), "node", "--test", filepath.Join("testdata", "omp-rules.test.mjs"))
	command.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}
