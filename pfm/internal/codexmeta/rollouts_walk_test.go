package codexmeta

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestWalkRolloutsFindsCompressedRolloutsAndPrefersThePlainTwin(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, SessionsDir, "2026", "09", "20")
	compressed := writeCompressed(t, filepath.Join(day, "rollout-2026-09-20T08-00-00-c.jsonl.zst"),
		metaLine(`{"id":"c"}`))
	plain := filepath.Join(day, "rollout-2026-09-20T08-00-00-a.jsonl")
	writeCompressed(t, plain+".zst", metaLine(`{"id":"a-stale"}`))
	writeFile(t, plain, metaLine(`{"id":"a"}`))
	writeCompressed(t, filepath.Join(day, "notes.zst"), metaLine(`{"id":"n"}`))

	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir)
	var got []string
	for _, rollout := range rollouts {
		got = append(got, filepath.Base(rollout.Path))
	}
	want := []string{filepath.Base(plain), filepath.Base(compressed)}
	if !slices.Equal(got, want) || len(errs) != 0 {
		t.Fatalf("walk = %q, errs %v; want %q (the plain twin wins, a non-rollout .zst is no rollout)", got, errs, want)
	}
	header, err := ReadHeader(rollouts[1].Path)
	if err != nil || header.ID != "c" {
		t.Fatalf("ReadHeader(%s) = %q, %v; want the decompressed session_meta id c", rollouts[1].Path, header.ID, err)
	}
	kept := PreferPlain([]string{plain + ".zst", plain, compressed})
	if !slices.Equal(kept, []string{plain, compressed}) {
		t.Fatalf("PreferPlain = %q, want %q", kept, []string{plain, compressed})
	}
}

func TestWalkRolloutsListsEachSubtreeInOrderAndSkipsTheHome(t *testing.T) {
	home := t.TempDir()
	const old = "archived_sessions/rollout-2026-09-01T08-00-00-old.jsonl"
	for _, name := range []string{
		"sessions/2026/09/21/rollout-2026-09-21T08-00-00-b.jsonl",
		"sessions/2026/09/20/rollout-2026-09-20T08-00-00-a.jsonl",
		"sessions/2026/09/20/notes.jsonl",
		old,
		"rollout-backup-2026-09-01T08-00-00-old.jsonl",
	} {
		writeFile(t, filepath.Join(home, name), "{}\n")
	}
	link(t, filepath.Join(home, old), filepath.Join(home, "sessions", "rollout-2026-09-22T08-00-00-link.jsonl"))
	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir, ArchivedSessionsDir, "absent")
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil || len(errs) != 0 {
		t.Fatalf("errs = %v, %v", errs, err)
	}
	var got []string
	for _, rollout := range rollouts {
		rel, err := filepath.Rel(resolved, rollout.Path)
		if err != nil || rollout.Size != 3 || rollout.ModTime.IsZero() {
			t.Fatalf("%s: size %d mtime %v, %v", rel, rollout.Size, rollout.ModTime, err)
		}
		got = append(got, filepath.ToSlash(rel))
	}
	want := []string{
		"sessions/2026/09/20/rollout-2026-09-20T08-00-00-a.jsonl",
		"sessions/2026/09/21/rollout-2026-09-21T08-00-00-b.jsonl",
		old,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("walk = %q, want %q", got, want)
	}
}

// A link whose target is missing is a place nobody could look, at the subtree
// itself or above it; a plain absent directory holds nothing.
func TestWalkRolloutsReportsADanglingLinkAsUnlooked(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "unmounted")
	linked := filepath.Join(root, "linked-subtree")
	bare := filepath.Join(root, "bare")
	for _, dir := range []string{linked, bare} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	linkedHome := filepath.Join(root, "linked-home")
	linkedBare := filepath.Join(root, "linked-bare")
	link(t, missing, filepath.Join(linked, SessionsDir))
	link(t, missing, linkedHome)
	link(t, bare, linkedBare)
	refusal := func(home, link string) string {
		return fmt.Sprintf("[resolve Codex rollout root %q: link %q points to a missing target]",
			filepath.Join(home, SessionsDir), link)
	}
	inner := filepath.Join(linkedHome, "inner")
	for _, tc := range []struct{ name, home, errs string }{
		{"the sessions link dangles", linked, refusal(linked, filepath.Join(linked, SessionsDir))},
		{"the home link dangles", linkedHome, refusal(linkedHome, linkedHome)},
		{"an absent home", filepath.Join(root, "absent"), "[]"},
		{"a home without sessions", root, "[]"},
		{"a linked home without sessions", linkedBare, "[]"},
		{"a link dangles two levels up", inner, refusal(inner, linkedHome)},
	} {
		rollouts, errs := WalkRollouts(context.Background(), tc.home, SessionsDir)
		if got := fmt.Sprint(errs); len(rollouts) != 0 || got != tc.errs {
			t.Errorf("%s: rollouts %v, errs %s; want errs %s", tc.name, rollouts, got, tc.errs)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	rollouts, errs := WalkRollouts(cancelled, filepath.Join(root, "absent"), SessionsDir)
	if got := fmt.Sprint(errs); len(rollouts) != 0 || got != "[context canceled]" {
		t.Fatalf("a cancelled walk over nothing: rollouts %v, errs %s; want [context canceled]", rollouts, got)
	}
}

func TestWalkRolloutsReportsAnUnreadableSubtreeAndKeepsTheRest(t *testing.T) {
	home := t.TempDir()
	// sessions is a link to itself: resolving it fails for any user, root included.
	link(t, "sessions", filepath.Join(home, "sessions"))
	writeFile(t, filepath.Join(home, "archived_sessions", "rollout-2026-09-20T08-00-00-x.jsonl"), "")
	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir, ArchivedSessionsDir)
	if len(rollouts) != 1 || filepath.Base(filepath.Dir(rollouts[0].Path)) != ArchivedSessionsDir {
		t.Fatalf("rollouts = %+v, want archived_sessions' one", rollouts)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "sessions") {
		t.Fatalf("errs = %v, want the looping sessions root named once", errs)
	}
}
