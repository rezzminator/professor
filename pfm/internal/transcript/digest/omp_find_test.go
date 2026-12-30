package digest

import (
	"path/filepath"
	"slices"
	"testing"
)

// A chat's id is its file name's; a file renamed by hand is found by its header.
func TestOMPChatsAreFoundByNameOrHeader(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "-work-garden")
	named := writeOMPLines(t, filepath.Join(dir, "2026-10-08T08-00-00-000Z_0199a555.jsonl"), ompFixtureHeader)
	renamed := writeOMPLines(t, filepath.Join(dir, "leaves.jsonl"), ompFixtureHeader)
	writeOMPLines(t, filepath.Join(dir, "other.jsonl"), `{"type":"change"}`)
	finder := &resolver{env: Env{OMPRoots: []string{root, filepath.Join(root, "absent")}}}
	for id, want := range map[string][]string{
		"0199a555": {named}, "0199a444": {renamed}, "0199a": {named, renamed}, "f": nil,
	} {
		if got, failed := finder.ompIDHits(id); !slices.Equal(got, want) || len(failed) != 0 {
			t.Errorf("ompIDHits(%s) = %q, failed %v; want %q", id, got, failed, want)
		}
	}
	chats, failed := finder.ompChats()
	var titles []string
	for _, chat := range chats {
		titles = append(titles, filepath.Base(chat.path)+" "+chat.head.Title)
	}
	want := []string{"2026-10-08T08-00-00-000Z_0199a555.jsonl Rake the leaves", "leaves.jsonl Rake the leaves"}
	if !slices.Equal(titles, want) || len(failed) != 0 {
		t.Errorf("ompChats = %q, failed %v; want %q", titles, failed, want)
	}
}
