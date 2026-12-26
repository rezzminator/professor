package main

import (
	"os"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestTranscriptSessionDeduplicatesSameSessionIDBeforeAmbiguity(t *testing.T) {
	const (
		excerpt = "the same session appears twice"
		id      = "11111111-1111-4111-8111-111111111111"
	)
	root := t.TempDir()
	first := filepath.Join(root, "a", "projects")
	second := filepath.Join(root, "z", "projects")
	writeResumeTranscript(t, first, id, excerpt)
	writeResumeTranscript(t, second, id, excerpt)

	target, found, err := sessionNamedByTranscript(excerpt, resumeTranscriptRuntime(root, first, second))
	if err != nil {
		t.Fatalf("sessionNamedByTranscript() error = %v, want one session after duplicate-ID dedupe", err)
	}
	if !found {
		t.Fatal("sessionNamedByTranscript() found=false, want the duplicated session")
	}
	if target != id {
		t.Fatalf("sessionNamedByTranscript() = %q, want %q", target, id)
	}
}

func TestTranscriptSessionKeepsDistinctEqualHitsAmbiguous(t *testing.T) {
	const excerpt = "two distinct sessions say this"
	root := t.TempDir()
	first := filepath.Join(root, "a", "projects")
	second := filepath.Join(root, "z", "projects")
	writeResumeTranscript(t, first, "22222222-2222-4222-8222-222222222222", excerpt)
	writeResumeTranscript(t, second, "33333333-3333-4333-8333-333333333333", excerpt)

	_, found, err := sessionNamedByTranscript(excerpt, resumeTranscriptRuntime(root, first, second))
	if found {
		t.Fatal("sessionNamedByTranscript() found=true, want distinct equal-hit sessions to remain ambiguous")
	}
	if err == nil ||
		err.Error() != "excerpt is ambiguous between 22222222-2222-4222-8222-222222222222 and 33333333-3333-4333-8333-333333333333" {
		t.Fatalf("sessionNamedByTranscript() error = %v, want named distinct-session ambiguity", err)
	}
}

func resumeTranscriptRuntime(home string, roots ...string) commandRuntime {
	return commandRuntime{Paths: paths.Values{
		Home:  home,
		Roots: map[pfmengine.ID][]string{pfmengine.Claude: roots},
	}}
}

func writeResumeTranscript(t *testing.T, root, id, excerpt string) {
	t.Helper()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"user","message":{"content":"` + excerpt + `"}}
`
	if err := os.WriteFile(filepath.Join(project, id+".jsonl"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTranscriptSessionCountsTwoAccountCopiesOfAnIDOnce(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	root := t.TempDir()
	first := filepath.Join(root, "a", "projects")
	second := filepath.Join(root, "z", "projects")
	writeResumeTranscript(t, first, id, "copy")
	writeResumeTranscript(t, second, id, "copy")

	for _, target := range []string{id, id[:8]} {
		got, found, err := sessionNamedByTranscript(target, resumeTranscriptRuntime(root, first, second))
		if err != nil || !found || got != id {
			t.Errorf("sessionNamedByTranscript(%q) = %q, %v, %v; want %q", target, got, found, err, id)
		}
	}
}
