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

func TestWalkRolloutsFindsCompressedRolloutsAndPrefersThePlainTwin(t *testing.T) {
	home := t.TempDir()
	day := filepath.Join(home, SessionsDir, "2026", "09", "20")
	meta := func(id string) string { return `{"type":"session_meta","payload":{"id":"` + id + `"}}` + "\n" }
	compressed := filepath.Join(day, "rollout-2026-09-20T08-00-00-c.jsonl.zst")
	writeCompressed(t, compressed, meta("c"))
	plain := filepath.Join(day, "rollout-2026-09-20T08-00-00-a.jsonl")
	writeCompressed(t, plain+".zst", meta("a-stale"))
	if err := os.WriteFile(plain, []byte(meta("a")), 0o600); err != nil {
		t.Fatal(err)
	}
	writeCompressed(t, filepath.Join(day, "notes.zst"), meta("n"))

	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir)
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	var got []string
	for _, rollout := range rollouts {
		got = append(got, filepath.Base(rollout.Path))
	}
	want := []string{filepath.Base(plain), filepath.Base(compressed)}
	if !slices.Equal(got, want) {
		t.Fatalf("walk = %q, want %q (the plain twin wins, a non-rollout .zst is no rollout)", got, want)
	}
	header, err := ReadHeader(rollouts[1].Path)
	if err != nil || header.ID != "c" {
		t.Fatalf("ReadHeader(%s) = %q, %v; want the decompressed session_meta id c", rollouts[1].Path, header.ID, err)
	}
	if id := RolloutID(filepath.Base(rollouts[1].Path)); id != "c" {
		t.Fatalf("RolloutID(%s) = %q, want c", rollouts[1].Path, id)
	}
	kept := PreferPlain([]string{plain + ".zst", plain, compressed})
	if !slices.Equal(kept, []string{plain, compressed}) {
		t.Fatalf("PreferPlain = %q, want %q", kept, []string{plain, compressed})
	}
}

func TestWalkRolloutsListsEachSubtreeInOrderAndSkipsTheHome(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{
		"sessions/2026/09/21/rollout-2026-09-21T08-00-00-b.jsonl",
		"sessions/2026/09/20/rollout-2026-09-20T08-00-00-a.jsonl",
		"sessions/2026/09/20/notes.jsonl",
		"archived_sessions/rollout-2026-09-01T08-00-00-old.jsonl",
		"rollout-backup-2026-09-01T08-00-00-old.jsonl",
	} {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(home, "sessions", "rollout-2026-09-22T08-00-00-link.jsonl")
	if err := os.Symlink(
		filepath.Join(home, "archived_sessions", "rollout-2026-09-01T08-00-00-old.jsonl"),
		link,
	); err != nil {
		t.Fatal(err)
	}
	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir, ArchivedSessionsDir, "absent")
	if len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	resolved, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, rollout := range rollouts {
		rel, err := filepath.Rel(resolved, rollout.Path)
		if err != nil {
			t.Fatal(err)
		}
		if rollout.Size != 3 || rollout.ModTime.IsZero() {
			t.Fatalf("%s: size %d mtime %v", rel, rollout.Size, rollout.ModTime)
		}
		got = append(got, rel)
	}
	want := []string{
		"sessions/2026/09/20/rollout-2026-09-20T08-00-00-a.jsonl",
		"sessions/2026/09/21/rollout-2026-09-21T08-00-00-b.jsonl",
		"archived_sessions/rollout-2026-09-01T08-00-00-old.jsonl",
	}
	if len(got) != len(want) {
		t.Fatalf("walk = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != filepath.FromSlash(want[i]) {
			t.Fatalf("walk = %q, want %q", got, want)
		}
	}
}

// A link whose target is missing is a place nobody could look, at the subtree
// itself or above it; a plain absent directory holds nothing.
func TestWalkRolloutsReportsADanglingLinkAsUnlooked(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "unmounted")
	linked := filepath.Join(root, "linked-subtree")
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(missing, filepath.Join(linked, SessionsDir)); err != nil {
		t.Fatal(err)
	}
	linkedHome := filepath.Join(root, "linked-home")
	if err := os.Symlink(missing, linkedHome); err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(root, "bare")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedBare := filepath.Join(root, "linked-bare")
	if err := os.Symlink(bare, linkedBare); err != nil {
		t.Fatal(err)
	}
	refusal := func(home, link string) string {
		return fmt.Sprintf("[resolve Codex rollout root %q: link %q points to a missing target]",
			filepath.Join(home, SessionsDir), link)
	}
	for _, tc := range []struct{ name, home, errs string }{
		{"the sessions link dangles", linked, refusal(linked, filepath.Join(linked, SessionsDir))},
		{"the home link dangles", linkedHome, refusal(linkedHome, linkedHome)},
		{"an absent home", filepath.Join(root, "absent"), "[]"},
		{"a home without sessions", root, "[]"},
		{"a linked home without sessions", linkedBare, "[]"},
		{
			"a link dangles two levels up", filepath.Join(linkedHome, "inner"),
			refusal(filepath.Join(linkedHome, "inner"), linkedHome),
		},
	} {
		rollouts, errs := WalkRollouts(context.Background(), tc.home, SessionsDir)
		if got := fmt.Sprint(errs); len(rollouts) != 0 || got != tc.errs {
			t.Fatalf("%s: rollouts %v, errs %s; want errs %s", tc.name, rollouts, got, tc.errs)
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
	if err := os.Symlink("sessions", filepath.Join(home, "sessions")); err != nil {
		t.Fatal(err)
	}
	archived := filepath.Join(home, "archived_sessions")
	if err := os.MkdirAll(archived, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archived, "rollout-2026-09-20T08-00-00-x.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rollouts, errs := WalkRollouts(context.Background(), home, SessionsDir, ArchivedSessionsDir)
	if len(rollouts) != 1 || filepath.Base(filepath.Dir(rollouts[0].Path)) != ArchivedSessionsDir {
		t.Fatalf("rollouts = %+v, want archived_sessions' one", rollouts)
	}
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "sessions") {
		t.Fatalf("errs = %v, want the looping sessions root named once", errs)
	}
}
