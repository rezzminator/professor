package codexmeta

import (
	"context"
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
