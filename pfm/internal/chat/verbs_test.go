package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) {
	// The composition root (cmd/pfm/engines.go) wires the engines in
	// production. A package test wires every engine's index source — a scan
	// refuses an engine it cannot index — and the matchers its gathers use.
	index.RegisterSource(pfmengine.Claude, claudeengine.Source{})
	index.RegisterSource(pfmengine.Codex, codexengine.Source{})
	index.RegisterSource(pfmengine.OpenCode, opencodeengine.Source{})
	index.RegisterSource(pfmengine.OMP, ompengine.Source{})
	gather.RegisterMatcher(pfmengine.Claude, claudeengine.Matcher{})
	gather.RegisterMatcher(pfmengine.Codex, codexengine.Matcher{})
	os.Exit(testjail.Run(m))
}

// seedClaudeChat writes a resumable Claude transcript into a jailed fleet's
// Claude root (testjail.Fleet's root): an opening user turn, then records.
// The verbs' own scan indexes it, so the chat is addressable by id with no
// server behind it.
func seedClaudeChat(t *testing.T, root, id string, records ...string) {
	t.Helper()
	directory := filepath.Join(root, "claude", "project")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := append([]string{
		`{"type":"user","cwd":"/work/project","message":{"content":"wire the verb layer through the fleet"}}`,
	}, records...)
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(directory, id+".jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// assistantSaid is an assistant transcript record carrying text.
func assistantSaid(text string) string {
	return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + text + `"}]}}`
}
