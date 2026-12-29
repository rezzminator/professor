package index

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/store"
)

func TestRefreshCodexLineageFullDeltaAndUnrelatedFiles(t *testing.T) {
	database := openIndexStore(t)
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rollout-child.jsonl")
	prompt := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}` + "\n"
	meta := `{"type":"session_meta","payload":{"thread_source":"user"}}` + "\n"
	must(t, os.WriteFile(path, []byte(meta+prompt+prompt), 0o600))
	must(t, database.UpsertRollout(
		ctx,
		store.Rollout{ID: "child", Path: path, SessionID: "parent", UserThread: true, PromptCount: 1},
	))
	// A missing unrelated file must not be visited or pruned by a clear.
	must(t, database.UpsertRollout(
		ctx,
		store.Rollout{ID: "other", Path: filepath.Join(t.TempDir(), "missing.jsonl"), UserThread: true, PromptCount: 7},
	))
	for want := int64(2); want <= 3; want++ {
		must(t, RefreshCodexLineage(ctx, database, "child"))
		lineage, found, err := database.CodexLineage(ctx, "child")
		if err != nil || !found || lineage.RootID != "parent" || lineage.PromptCount != want {
			t.Fatalf("lineage=%#v found=%v err=%v want prompts=%d", lineage, found, err, want)
		}
		// Repeating a refresh must not double-count the same tail.
		must(t, RefreshCodexLineage(ctx, database, "child"))
		must(t, os.WriteFile(path, []byte(meta+prompt+prompt+prompt), 0o600))
	}
	other, found, err := database.Rollout(ctx, "other")
	if err != nil || !found || other.PromptCount != 7 {
		t.Fatalf("unrelated row changed: %#v %v %v", other, found, err)
	}
}
