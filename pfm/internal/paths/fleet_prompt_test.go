package paths

import (
	"errors"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// omp takes no fleet prompt: asking for its path is refused, not answered with a file that does not exist.
func TestOMPHasNoGeneratedHarnessPrompt(t *testing.T) {
	path, err := GeneratedHarnessPrompt(t.TempDir(), pfmengine.OMP)
	if path != "" || !errors.Is(err, ErrNoFleetPrompt) {
		t.Fatalf("GeneratedHarnessPrompt(omp) = %q, %v; want ErrNoFleetPrompt", path, err)
	}
}
