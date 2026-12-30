package store

import (
	"context"
	"slices"
	"testing"
)

func TestOMPSessionsAreWrittenOverAndDeletedByID(t *testing.T) {
	ctx := context.Background()
	database := openTestStore(t)
	t.Cleanup(func() { _ = database.Close() })
	full := OMPSession{
		ID: "a", Path: "/s/a.jsonl", Size: 1, MTimeNS: 2, Device: 14, Inode: 3, ParsedOffset: 4,
		Anchor: "\xa9 end\n", Title: "t", UserTitle: true,
		Directory: "/w", ParentID: "p", Model: "acme/pear", FirstPrompt: "hi", PromptCount: 5, AssistantCount: 6,
		TokensInput: 7, TokensOutput: 8, TokensCacheRead: 9, TokensCacheWrite: 10, CostNanoUSD: 11,
		TimeCreatedMS: 12, TimeUpdatedMS: 13, Fault: "torn",
	}
	newer := OMPSession{ID: "b", Path: "/s/b.jsonl", TimeUpdatedMS: 99}
	must(
		t,
		database.UpsertOMPSessions(ctx, []OMPSession{{ID: "a", Path: "/s/old.jsonl", Title: "before"}, newer, full}),
	)
	got, err := database.OMPSessions(ctx)
	must(t, err)
	if want := []OMPSession{newer, full}; !slices.Equal(got, want) {
		t.Fatalf("OMPSessions = %+v\nwant the newest first, each as last written: %+v", got, want)
	}
	must(t, database.DeleteOMPSessions(ctx, []string{"b", "never"}))
	if got, err = database.OMPSessions(ctx); err != nil || !slices.Equal(got, []OMPSession{full}) {
		t.Fatalf("after a delete: %+v, %v", got, err)
	}
	if err := database.UpsertOMPSessions(ctx, []OMPSession{{Path: "/s/nameless.jsonl"}}); err == nil {
		t.Fatal("a session with no id was written")
	}
}
