package installer

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestOMPAccountsShareTheFirstOnesChats: a second account's home is made with
// links to the first one's chats and settings and no login; what the user keeps
// there stays, an empty directory gives way, and a second run changes nothing.
func TestOMPAccountsShareTheFirstOnesChats(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first, second := filepath.Join(root, "agent"), filepath.Join(root, "profiles", "2", "agent")
	writeFixture(t, filepath.Join(first, "agent.db"), "login one")
	writeFixture(t, filepath.Join(first, "APPEND_SYSTEM.md"), "mine\n")
	writeFixture(t, filepath.Join(first, "sessions", "-p", "a.jsonl"), "{}\n")
	var output bytes.Buffer
	e := &engine{options: Options{Mode: ModeDryRun, OMPHomes: []string{first, second}, Stdout: &output}}
	if err := e.wireOMPAccounts(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(second); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a preview made the home: %v", err)
	}
	if got := e.ompHomesPresent(); !slices.Equal(got, []string{first}) {
		t.Fatalf("a preview would ask omp about %q, want the first home alone", got)
	}

	e.apply, e.options.Mode = true, ModeApply
	writeFixture(t, filepath.Join(second, "commands", "own.md"), "kept\n")
	if err := os.MkdirAll(filepath.Join(second, "blobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := e.wireOMPAccounts(); err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, filepath.Join(second, "sessions", "-p", "a.jsonl")); got != "{}\n" {
		t.Errorf("the first account's chat reads %q from the second", got)
	}
	if got := readFixture(t, filepath.Join(second, "APPEND_SYSTEM.md")); got != "mine\n" {
		t.Errorf("the user's own prompt file reads %q from the second", got)
	}
	for _, name := range []string{"blobs", "config.yml"} { // the config is linked before omp first writes one
		if target, err := os.Readlink(filepath.Join(second, name)); err != nil || target != filepath.Join(first, name) {
			t.Errorf("%s links to %q (%v)", name, target, err)
		}
	}
	for _, name := range []string{"agent.db", "SYSTEM.md"} {
		if _, err := os.Lstat(filepath.Join(second, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the second home has %s: %v", name, err)
		}
	}
	if got := readFixture(t, filepath.Join(second, "commands", "own.md")); got != "kept\n" ||
		!strings.Contains(output.String(), "commands has content of its own: kept") {
		t.Errorf("the user's own commands: %q\n%s", got, output.String())
	}
	if got := OMPApart(first, second); !slices.Equal(got, []string{"commands"}) {
		t.Errorf("apart = %q, want the kept commands", got)
	}
	if got := OMPApart(first, first); got != nil {
		t.Errorf("the first account is apart from itself: %q", got)
	}

	before := tree(t, root)
	if err := e.wireOMPAccounts(); err != nil {
		t.Fatal(err)
	}
	if after := tree(t, root); len(after) != len(before) {
		t.Errorf("a second run changed the homes: %d entries, had %d", len(after), len(before))
	}
}
