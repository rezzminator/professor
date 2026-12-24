package installer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGlobalFilesLinkIntoTheStore: install links each top-level .md rule and .sh
// script, skips and names every other entry, preserves a real file that is not
// a byte copy as a conflict, and relinks a byte copy; an absent source is a skip line.
func TestGlobalFilesLinkIntoTheStore(t *testing.T) {
	t.Parallel()
	for registry, ext := range map[string]string{"rules": ".md", "scripts": ".sh"} {
		t.Run(registry, func(t *testing.T) { linkGlobalFilesIntoTheStore(t, registry, ext) })
	}
}

func linkGlobalFilesIntoTheStore(t *testing.T, registry, ext string) {
	t.Helper()
	wire := func(installer *engine) error {
		var failed error
		for _, files := range globalFileRegistries {
			failed = errors.Join(failed, installer.wireGlobalFiles(files))
		}
		return failed
	}
	home := t.TempDir()
	var output bytes.Buffer
	installer, first, _ := globalFanoutEngine(t, home, true, &output)
	repo := filepath.Join(home, "blueprint")

	if err := wire(installer); err != nil {
		t.Fatalf("wireGlobalFiles without a source: %v", err)
	}
	absent := "global " + registry + " source absent at " + filepath.Join(repo, "templates", "global", registry)
	if !strings.Contains(output.String(), absent) {
		t.Fatalf("an absent rules source is not a skip line:\n%s", output.String())
	}

	rules := filepath.Join(repo, "templates", "global", registry)
	writeFixture(t, filepath.Join(rules, "linked"+ext), "a rule\n")
	writeFixture(t, filepath.Join(rules, "edited"+ext), "shipped\n")
	writeFixture(t, filepath.Join(rules, "copied"+ext), "shipped copy\n")
	writeFixture(t, filepath.Join(rules, "notes.txt"), "not a rule\n")
	writeFixture(t, filepath.Join(rules, "nested", "deep"+ext), "not top level\n")
	writeFixture(t, filepath.Join(first, registry, "edited"+ext), "my edited rule\n")
	writeFixture(t, filepath.Join(first, registry, "copied"+ext), "shipped copy\n")

	if err := wire(installer); err != nil {
		t.Fatalf("wireGlobalFiles: %v", err)
	}
	assertFanoutLink(t, filepath.Join(first, registry, "linked"+ext), filepath.Join(rules, "linked"+ext))
	assertFanoutLink(t, filepath.Join(first, registry, "copied"+ext), filepath.Join(rules, "copied"+ext))
	if got := readFixture(t, filepath.Join(first, registry, "edited"+ext)); got != "my edited rule\n" {
		t.Fatalf("the edited rule was overwritten: %q", got)
	}
	for _, want := range []string{
		"CONFLICT " + filepath.Join(first, registry, "edited"+ext),
		filepath.Join(rules, "notes.txt") + " is not a regular " + ext + " file",
		filepath.Join(rules, "nested") + " is not a regular " + ext + " file",
	} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("install output lacks %q:\n%s", want, output.String())
		}
	}
	for _, name := range []string{"notes.txt", "nested"} {
		if _, err := os.Lstat(filepath.Join(first, registry, name)); err == nil {
			t.Fatalf("install linked the non-rule entry %s", name)
		}
	}
}
