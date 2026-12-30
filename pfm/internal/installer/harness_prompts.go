package installer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	harnessprompts "github.com/rezzminator/professor/pfm/harness-prompts"
	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/codexprompt"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// HarnessPrompt composes one engine's prompt from repo's harness
// prompt tree, else the embedded one; Codex's goes through codexprompt, which
// applies the mappings role seats and doctor read. It is the one door to the
// bytes install writes: the fence gate's composer (cmd/harness-prompts-compose)
// calls it to hold the tracked pfm/harness-prompts/generated equal to them.
func HarnessPrompt(repo string, id pfmengine.ID) ([]byte, error) {
	if !paths.CarriesFleetPrompt(id) {
		return nil, fmt.Errorf("%s harness prompt: %w", pfmengine.MustLookup(id).LongName, paths.ErrNoFleetPrompt)
	}
	if id == pfmengine.Codex {
		prompt, err := codexprompt.FleetPrompt(repo)
		return []byte(prompt), err
	}
	return harnessprompts.Composed(repo, pfmengine.MustLookup(id).LongName)
}

// generateHarnessPrompts runs before any install consumer. It composes from the
// clone's parts, so an edited part lands with no rebuild; the files it writes
// are tracked, and the fence gate holds them equal to a fresh composition. A
// dry run plans the same bytes without writing, and unchanged files keep their
// timestamps.
func (installer *engine) generateHarnessPrompts() error {
	repo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return fmt.Errorf("resolve harness prompt source repository: %w", err)
	}
	// One engine's failure costs that engine's prompt and its consumers alone:
	// a FAIL row names it, and every other engine's prompt still lands.
	for _, id := range pfmengine.All() {
		if !paths.CarriesFleetPrompt(id) {
			continue
		}
		if err := installer.generateHarnessPrompt(repo, id); err != nil {
			if installer.failedPrompts == nil {
				installer.failedPrompts = map[pfmengine.ID]bool{}
			}
			installer.failedPrompts[id] = true
			installer.deferFailure(installer.fail(fmt.Errorf("generate harness prompts: %w", err)))
		}
	}
	return nil
}

func (installer *engine) generateHarnessPrompt(repo string, id pfmengine.ID) error {
	content, err := HarnessPrompt(repo, id)
	if err != nil {
		return fmt.Errorf("assemble %s harness prompt: %w", id, err)
	}
	if len(bytes.TrimSpace(content)) == 0 {
		return fmt.Errorf("assemble %s harness prompt: empty prompt", id)
	}
	target := paths.GeneratedHarnessPromptIn(repo, id)
	current, err := os.ReadFile(target)
	if err == nil && bytes.Equal(current, content) {
		installer.ok(target + " harness prompt")
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read generated harness prompt %s: %w", target, err)
	}
	return installer.change("generate harness prompt "+target, func() error {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create generated harness prompt directory %s: %w", filepath.Dir(target), err)
		}
		if err := atomicfile.Write(target, content, 0o644); err != nil {
			return fmt.Errorf("write generated harness prompt %s: %w", target, err)
		}
		return nil
	})
}

// skipFailedPrompt names a consumer skipped because its engine's prompt
// failed to generate this run; it reports whether to skip.
func (installer *engine) skipFailedPrompt(id pfmengine.ID, consumer string) bool {
	if !installer.failedPrompts[id] {
		return false
	}
	installer.skip(consumer + " skipped: the " + pfmengine.MustLookup(id).LongName +
		" harness prompt failed to generate above")
	return true
}

// generatedHarnessPrompt reads the file generation just wrote on apply. Plans
// use the future assembled bytes: a first install has no output to read yet.
func (installer *engine) generatedHarnessPrompt(id pfmengine.ID) ([]byte, error) {
	repo, err := installer.globalSourceRepoRoot()
	if err != nil {
		return nil, fmt.Errorf("resolve generated harness prompt: %w", err)
	}
	if !installer.apply {
		return HarnessPrompt(repo, id)
	}
	target := paths.GeneratedHarnessPromptIn(repo, id)
	content, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("read generated harness prompt %s: %w", target, err)
	}
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, fmt.Errorf("read generated harness prompt %s: empty prompt", target)
	}
	return content, nil
}
