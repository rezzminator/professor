package action

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestProfessorPromptPathUsesRecordedClone(t *testing.T) {
	home := t.TempDir()
	if _, err := ProfessorPromptPath(
		home,
	); err == nil ||
		!strings.Contains(err.Error(), "no source repository recorded") {
		t.Fatalf("missing marker error = %v", err)
	}
	repo := t.TempDir()
	if err := paths.WriteSourceRepoMarker(home, repo); err != nil {
		t.Fatal(err)
	}
	got, err := ProfessorPromptPath(home)
	want := filepath.Join(repo, "pfm", "harness-prompts", "generated", "claude.md")
	if err != nil || got != want {
		t.Fatalf("prompt path = %q, %v; want %q", got, err, want)
	}
}
