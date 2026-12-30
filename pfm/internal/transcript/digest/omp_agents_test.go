package digest

import (
	"path/filepath"
	"testing"
)

func TestOMPAgentsListsSessionFilesAlone(t *testing.T) {
	root := t.TempDir()
	chat := writeOMPLines(t, filepath.Join(root, "chat.jsonl"), ompFixtureHeader)
	folder := filepath.Join(root, "chat")
	writeOMPLines(t, filepath.Join(folder, "changes.jsonl"), `{"type":"change","path":"x"}`)
	const id = "0199a444-0000-7000-8000-00000000000f"
	got, err := ompAgents(chat)
	want := "SESSION " + id + " · " + chat + "\nAGENTS 0 — no sub-agent session below " + folder + "\n"
	if err != nil || got != want {
		t.Errorf("without a sub-agent = %q, %v; want %q", got, err, want)
	}
	agent := writeOMPLines(t, filepath.Join(folder, "Raker.jsonl"), ompFixtureHeader)
	got, err = ompAgents(chat)
	want = "SESSION " + id + " · " + chat + "\nAGENTS 1 below " + folder + "\nRaker.jsonl · agent ? · no title · " +
		"2026-10-08 08:00:00Z → 2026-10-08 08:00:00Z · 1 records · 161B · 0 calls\n"
	if err != nil || got != want {
		t.Errorf("with one = %q, %v; want %q", got, err, want)
	}
	if !isOMPSession(agent) || isOMPSession(filepath.Join(folder, "changes.jsonl")) || isOMPSession(root) {
		t.Error("isOMPSession: want the session file alone")
	}
}
