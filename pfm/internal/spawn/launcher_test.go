package spawn

import (
	"testing"
)

func TestCodexDefaultFooterComposerIsReady(t *testing.T) {
	capture := `╭───────────────────────────────────────────────────╮
│ >_ OpenAI Codex (v0.149.1)                        │
│ model:       gpt-5.6-sol xhigh   /model to change │
│ directory:   /worktree                            │
╰───────────────────────────────────────────────────╯

› Ask Codex to do anything

  gpt-5.6-sol xhigh · /worktree`
	if !composerReady(capture) {
		t.Fatal("Codex 0.149 default footer composer was not recognized")
	}
}
