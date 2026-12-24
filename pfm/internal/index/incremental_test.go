package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionCopiedIntoASecondProjectKeepsItsNewestFile(t *testing.T) {
	ctx := context.Background()
	projects := t.TempDir()
	setupIndexFixture(t)
	database := openIndexStore(t)
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	const session = "copied-session"
	content := `{"type":"user","cwd":"/work/copied","message":{"content":"copied"}}` + "\n"
	older := filepath.Join(projects, "a-older", session+".jsonl")
	newer := filepath.Join(projects, "b-newer", session+".jsonl")
	written := time.Unix(1_700_000_000, 0)
	for path, at := range map[string]time.Time{older: written, newer: written.Add(time.Hour)} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for pass, wantParsed := range []int{1, 0, 0} {
		counters := Counters{}
		if err := SyncClaude(ctx, database, []string{projects}, &counters); err != nil {
			t.Fatal(err)
		}
		row, found, err := database.Transcript(ctx, session)
		if err != nil || !found || row.Path != newer || counters.FullParsed != wantParsed {
			t.Fatalf("pass %d: path=%q parsed=%d found=%t err=%v, want %q parsed %d",
				pass, row.Path, counters.FullParsed, found, err, newer, wantParsed)
		}
	}
}
