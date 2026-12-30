package transcript

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestReadOMPHead(t *testing.T) {
	head, err := ReadOMPHead(writeOMP(t, ompSlotLine, ompHeaderLine))
	if err != nil || head.Title != "Prune the roses" || !head.UserTitle || head.CWD != "/work/garden" {
		t.Errorf("head = %+v, %v; want the slot's title, a user's", head, err)
	}
	head, err = ReadOMPHead(writeOMP(t, ompHeaderLine))
	if err != nil || head.Title != "Old name" || head.UserTitle {
		t.Errorf("a file without a slot = %+v, %v; want the header's automatic title", head, err)
	}
	if _, err := ReadOMPHead(writeOMP(t, `{"type":"change","path":"x"}`)); !errors.Is(err, ErrNoOMPSession) {
		t.Errorf("another file's error = %v, want ErrNoOMPSession", err)
	}
}

// Two accounts over one sessions directory list each chat once, under the first; one with chats of its own adds them.
func TestOMPSessionsListsSharedChatsOnce(t *testing.T) {
	base := t.TempDir()
	first, linked, own := filepath.Join(base, "1"), filepath.Join(base, "2"), filepath.Join(base, "3")
	chat := func(root, name string) string {
		path := filepath.Join(pfmengine.OMPSessionsRoot(root), "-a", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(ompHeaderLine+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	want := []string{chat(first, "one.jsonl"), chat(own, "two.jsonl")}
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(pfmengine.OMPSessionsRoot(first), pfmengine.OMPSessionsRoot(linked)); err != nil {
		t.Fatal(err)
	}
	got, errs := OMPSessions([]string{first, linked, own})
	if len(errs) != 0 || !slices.Equal(got, want) {
		t.Errorf("OMPSessions = %q, %v; want %q", got, errs, want)
	}
}

func TestFindOMPSession(t *testing.T) {
	root := t.TempDir()
	write := func(parts ...string) string {
		path := filepath.Join(append([]string{pfmengine.OMPSessionsRoot(root)}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(ompHeaderLine+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("-a", "2026-10-04T08-00-00-000Z_one.jsonl")
	newest := write("-b", "2026-10-05T08-00-00-000Z_one.jsonl")
	write("-b", "2026-10-05T08-00-00-000Z_one", "2026-10-06T08-00-00-000Z_child.jsonl")
	if got, err := FindOMPSession([]string{root}, "one"); err != nil || got != newest {
		t.Errorf("FindOMPSession(one) = %q, %v; want %q", got, err, newest)
	}
	if got, err := FindOMPSession([]string{root}, "child"); err != nil || got != "" {
		t.Errorf("a sub-agent's id = %q, %v; want no chat", got, err)
	}
}
