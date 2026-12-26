package codexmeta

import (
	"testing"
	"time"
)

// A torn line (Codex appends while pfm reads) and an entry with no id are errors;
// an entry with no readable stamp reports no time, never the zero instant.
func TestSessionIndexLines(t *testing.T) {
	const id = "01a09828-1306-74f3-9d73-81e3d3158ab9"
	line := `{"id":"` + id + `","thread_name":"PING_PROBE","updated_at":"2026-09-13T00:26:01.324772Z"}`
	entry, err := DecodeSessionIndexLine([]byte(line))
	if err != nil || entry.ID != id || entry.ThreadName != "PING_PROBE" {
		t.Fatalf("DecodeSessionIndexLine(%q) = %#v, %v; want %s named PING_PROBE", line, entry, err, id)
	}
	renamed, ok := entry.RenamedAt()
	want := time.Date(2026, 9, 13, 0, 26, 1, 324772000, time.UTC)
	if !ok || !renamed.Equal(want) {
		t.Fatalf("RenamedAt() = %v, %v; want %v, true", renamed, ok, want)
	}
	for _, line := range []string{`{"id":"01a0","thread_na`, `{"thread_name":"orphan"}`, ``} {
		if entry, err := DecodeSessionIndexLine([]byte(line)); err == nil {
			t.Errorf("DecodeSessionIndexLine(%q) = %#v, want an error", line, entry)
		}
	}
	for _, stamp := range []string{"", "yesterday"} {
		if renamed, ok := (SessionIndexEntry{ID: "a", UpdatedAt: stamp}).RenamedAt(); ok {
			t.Errorf("RenamedAt() for %q = %v, true; want no time", stamp, renamed)
		}
	}
}
