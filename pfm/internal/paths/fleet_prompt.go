package paths

import (
	"errors"
	"fmt"
	"path/filepath"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// ErrNoFleetPrompt is an engine that keeps its own default context by design: no fleet prompt is composed for it.
var ErrNoFleetPrompt = errors.New("the engine keeps its own context and has no fleet prompt")

// CarriesFleetPrompt is the one statement of which engines take Professor's fleet prompt: every engine but omp.
func CarriesFleetPrompt(id pfmengine.ID) bool { return id != pfmengine.OMP }

// GeneratedHarnessPrompt locates the installed engine prompt in the recorded clone; ErrNoFleetPrompt for an
// engine that takes none.
func GeneratedHarnessPrompt(home string, id pfmengine.ID) (string, error) {
	if !CarriesFleetPrompt(id) {
		return "", fmt.Errorf("%s harness prompt: %w", pfmengine.MustLookup(id).LongName, ErrNoFleetPrompt)
	}
	repo, err := ReadSourceRepoMarker(home)
	if err != nil {
		return "", fmt.Errorf("resolve generated harness prompt: %w", err)
	}
	return GeneratedHarnessPromptIn(repo, id), nil
}

// GeneratedHarnessPromptIn locates the engine prompt in the given clone.
func GeneratedHarnessPromptIn(repo string, id pfmengine.ID) string {
	return filepath.Join(repo, "pfm", "harness-prompts", "generated", pfmengine.MustLookup(id).LongName+".md")
}
