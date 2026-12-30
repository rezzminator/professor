package digest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const ompFixtureHeader = `{"type":"session","version":3,"id":"0199a444-0000-7000-8000-00000000000f",` +
	`"timestamp":"2026-10-08T08:00:00.000Z","cwd":"/work/garden","title":"Rake the leaves"}`

func writeOMPLines(t *testing.T, path string, lines ...string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// ompEvents digests one session of lines after the header, each event as its line, kind and text.
func ompEvents(t *testing.T, lines ...string) (*parsed, []string) {
	t.Helper()
	path := writeOMPLines(t, filepath.Join(t.TempDir(), "chat.jsonl"), append([]string{ompFixtureHeader}, lines...)...)
	p, err := parseTranscript(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	events := make([]string, len(p.events))
	for at, ev := range p.events {
		events[at] = joinNonEmpty(" ", ev.kind, ev.name, ev.text)
	}
	return p, events
}

// A parent the file lost cuts no history, and the digest says so.
func TestOMPDigestReadsOnPastAMissingParent(t *testing.T) {
	p, events := ompEvents(t,
		`{"type":"message","id":"a","parentId":null,"message":{"role":"user","content":"rake"}}`,
		`{"type":"message","id":"b","parentId":"a","message":{"role":"user","content":"left behind"}}`,
		`{"type":"model_change","id":"c","parentId":"a","model":"p/m"}`,
		`{"type":"mode_change","id":"d","parentId":"lost","mode":"plan"}`)
	if want := []string{"prompt rake", "note MODEL p/m", "note MODE plan"}; !slices.Equal(events, want) {
		t.Errorf("events = %q, want %q", events, want)
	}
	want := []string{warningPrefix + "entry lost of " + p.path +
		" is missing: its branch is read on from the entry written before"}
	if !slices.Equal(p.warnings, want) {
		t.Errorf("warnings = %q, want %q", p.warnings, want)
	}
	const branches = "BRANCHES 1 other in this file, not shown: 1 records, SKIPPED below as (other branch)"
	if got := branchesLine(p); got != branches {
		t.Errorf("branches = %q, want %q", got, branches)
	}
}
