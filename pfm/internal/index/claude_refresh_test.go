package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/store"
)

// One transcript's row follows its own file: an appended prompt is added to
// what was parsed, a file that shrank is read anew, and one that is gone keeps
// its row for a walk to judge.
func TestRefreshClaudeTranscriptFollowsItsFile(t *testing.T) {
	const id = "a1111111-1111-4111-8111-111111111111"
	prompt := func(text string) string {
		return `{"type":"user","cwd":"/work/project","message":{"content":"` + text + `"}}` + "\n"
	}
	ctx := context.Background()
	database, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	path := filepath.Join(t.TempDir(), id+".jsonl")
	row := store.Transcript{UUID: id, Path: path}
	type prompts struct {
		first, last string
		count       int64
	}
	for _, step := range []struct {
		name, body string
		want       prompts
	}{
		{"never parsed", prompt("first"), prompts{"first", "first", 1}},
		{"grown", prompt("first") + prompt("second"), prompts{"first", "second", 2}},
		{"shrunk", prompt("other"), prompts{"other", "other", 1}},
	} {
		if err := os.WriteFile(path, []byte(step.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := RefreshClaudeTranscript(ctx, database, row); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if row, _, err = database.Transcript(ctx, id); err != nil {
			t.Fatal(err)
		}
		if got := (prompts{row.FirstPrompt, row.LastPrompt, row.PromptCount}); got != step.want {
			t.Fatalf("%s: prompts = %+v, want %+v", step.name, got, step.want)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := RefreshClaudeTranscript(ctx, database, row); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refresh of a deleted file = %v, want os.ErrNotExist", err)
	}
	if _, kept, err := database.Transcript(ctx, id); err != nil || !kept {
		t.Fatalf("row of a deleted file kept = %t, %v; want it kept", kept, err)
	}
}
