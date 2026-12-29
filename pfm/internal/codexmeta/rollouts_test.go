package codexmeta

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeFile writes content at path, making its directory, and returns path.
func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeCompressed leaves content at path zstd-compressed, as Codex leaves a
// finished rollout; path names the .zst file.
func writeCompressed(t *testing.T, path, content string) string {
	t.Helper()
	plain := writeFile(t, strings.TrimSuffix(path, ".zst"), content)
	if got, err := CompressRollout(plain); err != nil || got != path {
		t.Fatalf("CompressRollout(%s) = %q, %v; want %q", plain, got, err, path)
	}
	if _, err := os.Stat(plain); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("plain file %s after CompressRollout: %v, want it removed", plain, err)
	}
	return path
}

func TestAgentPathRolloutsMatchesEitherAgentPathForm(t *testing.T) {
	home, extra := t.TempDir(), t.TempDir()
	direct := writeFile(t, filepath.Join(home, SessionsDir, "2026", "09", "29", "rollout-a.jsonl"),
		metaLine(`{"id":"a","agent_path":"/root/fix_1a"}`))
	spawned := writeFile(t, filepath.Join(home, ArchivedSessionsDir, "rollout-b.jsonl"),
		metaLine(`{"id":"b","source":{"subagent":{"thread_spawn":{"agent_path":"/root/fix_1a"}}}}`))
	broken := writeFile(t, filepath.Join(extra, "deep", "rollout-c.jsonl"), "{not json\n")
	writeFile(t, filepath.Join(extra, "rollout-d.jsonl"), metaLine(`{"id":"d","agent_path":"/root/other"}`))
	hits, unreadable, errs := AgentPathRollouts(context.Background(), []string{home}, []string{extra}, "/root/fix_1a")
	if !slices.Equal(hits, []string{direct, spawned}) || len(errs) != 0 {
		t.Errorf("AgentPathRollouts hits = %q, errs = %v; want %q, %q", hits, errs, direct, spawned)
	}
	if len(unreadable) != 1 || unreadable[0].Path != broken || unreadable[0].Err == nil {
		t.Errorf("unreadable = %+v, want %s with its error", unreadable, broken)
	}
}
