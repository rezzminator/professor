package store

import (
	"context"
	"reflect"
	"testing"
)

func TestChatCwdsListsEveryTranscriptAndRolloutDirectory(t *testing.T) {
	database := openTestStore(t)
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	ctx := context.Background()
	if err := database.UpsertTranscript(ctx, Transcript{
		UUID: "cc-one", Path: "/cc/one.jsonl", Size: 100, CWD: "/work/claude", PromptCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertRollout(ctx, Rollout{
		ID: "cx-one", Path: "/cx/one.jsonl", Size: 100, CWD: "/work/codex", UserThread: true, PromptCount: 1,
	}); err != nil {
		t.Fatal(err)
	}
	got, err := database.ChatCwds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/work/claude", "/work/codex"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ChatCwds = %#v, want %#v", got, want)
	}
}
