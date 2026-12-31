//go:build jail

package installer

// What omp's model gets and what omp may send is the subject: a real Node runs professor-rules.ts and professor-web.ts.

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// runNode runs one file of testdata over the embedded assets.
func runNode(t *testing.T, file string) {
	t.Helper()
	command := exec.CommandContext(t.Context(), "node", "--test", filepath.Join("testdata", file))
	command.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
}

// TestOMPRulesReachTheModel: the project's rules and this clone's global ones.
func TestOMPRulesReachTheModel(t *testing.T) {
	runNode(t, "omp-rules.test.mjs")
}

// TestOMPNeverAsksTheReaderProxy: no request of omp's reaches r.jina.ai.
func TestOMPNeverAsksTheReaderProxy(t *testing.T) {
	runNode(t, "omp-web.test.mjs")
}
