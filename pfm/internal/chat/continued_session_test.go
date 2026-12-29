package chat

import (
	"context"
	"io"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/store"
)

func TestContinuedSessionNamesTheNewestSegmentAndItsTranscript(t *testing.T) {
	memoryFleet(t)
	ctx := context.Background()
	index, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	for _, transcript := range []store.Transcript{
		{UUID: "first", Path: "/p/first.jsonl", Size: 1, PromptCount: 1, ContinuedIn: "second"},
		{UUID: "second", Path: "/p/second.jsonl", Size: 1, PromptCount: 1},
	} {
		if err := index.UpsertTranscript(ctx, transcript); err != nil {
			t.Fatal(err)
		}
	}
	if err := index.Close(); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ id, tail, path string }{
		{"first", "second", "/p/second.jsonl"},
		{"second", "second", "/p/second.jsonl"},
		{"unknown", "unknown", ""},
		{"", "", ""},
	} {
		tail, path, err := continuedSession(ctx, row.id, io.Discard)
		if err != nil || tail != row.tail || path != row.path {
			t.Fatalf("continuedSession(%q) = %q, %q, %v; want %q, %q", row.id, tail, path, err, row.tail, row.path)
		}
	}
}
