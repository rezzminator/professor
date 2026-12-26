package codexmeta

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func metaLine(payload string) string {
	return `{"type":"session_meta","payload":` + payload + `}` + "\n"
}

func TestDecodeSourcesKindLineageAndRole(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		kind          Kind
		parent, role  string
	}{
		{"legacy cli", `{"id":"root","source":"cli"}`, User, "", "cli"},
		{"continued root", `{"id":"next","session_id":"original","thread_source":"user"}`, User, "original", "user"},
		{
			"nested child", `{"id":"child","source":{"subagent":{"thread_spawn":{"parent_thread_id":"root"}}}}`,
			Subagent, "root", "",
		},
		{
			"explicit child", `{"id":"child","thread_source":"subagent","parent_thread_id":"root"}`,
			Subagent, "root", "subagent",
		},
		{"no source at all", `{"id":"ambiguous"}`, Unknown, "", ""},
		{"a sub-agent role string", `{"source":{"subagent":"review"},"thread_source":"subagent"}`, Subagent, "", "review"},
		{
			"a spawned sub-agent falls to thread_source",
			`{"source":{"subagent":{"thread_spawn":{}}},"thread_source":"subagent"}`, Subagent, "", "subagent",
		},
		{"a null subagent member gives its key", `{"source":{"subagent":null,"x":"y"}}`, Subagent, "", "subagent"},
		{"the first member's value", `{"source":{"exec":"runner"}}`, Unknown, "", "runner"},
		{"a null first member gives its key", `{"source":{"mcp":null}}`, Unknown, "", "mcp"},
		{"integer keys come first", `{"source":{"b":"late","7":"seven","2":"two"}}`, Unknown, "", "two"},
		{"an empty source falls to thread_source", `{"source":"","thread_source":"user"}`, User, "", "user"},
		{"an empty source object", `{"source":{}}`, Unknown, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Decode([]byte(metaLine(tc.payload)))
			if err != nil || got.Kind != tc.kind || got.LineageParent != tc.parent || got.Role() != tc.role {
				t.Fatalf("header=%+v role=%q err=%v; want kind %v parent %q role %q",
					got, got.Role(), err, tc.kind, tc.parent, tc.role)
			}
		})
	}
}

func TestDecodeReadsThePayloadIdentityTokensNeed(t *testing.T) {
	got, err := Decode([]byte(`{"timestamp":"2026-09-20T06:00:09.000Z",` + metaLine(
		`{"id":"child","session_id":"root","timestamp":"2026-09-20T06:00:01.250Z","cwd":"/work/demo",` +
			`"context_window":{"window_id":"win-7"},` +
			`"source":{"subagent":{"thread_spawn":{"parent_thread_id":"root","agent_path":"/root/fix_1a"}}},` +
			`"thread_source":"subagent"}`)[1:]))
	if err != nil {
		t.Fatal(err)
	}
	want := [...]string{"child", "root", "/work/demo", "2026-09-20T06:00:01.250Z", "/root/fix_1a", "win-7", "root"}
	have := [...]string{
		got.ID, got.SessionID, got.CWD, got.Timestamp, got.AgentPath,
		got.ContextWindow.WindowID, got.ParentThreadID,
	}
	if have != want {
		t.Fatalf("fields = %q, want %q", have, want)
	}
	explicit, err := Decode([]byte(metaLine(
		`{"agent_path":"/root/own","source":{"subagent":{"thread_spawn":{"agent_path":"/root/spawn"}}}}`)))
	if err != nil || explicit.AgentPath != "/root/own" {
		t.Fatalf("agent path = %q, %v; want the payload's own /root/own", explicit.AgentPath, err)
	}
	// a member only pfm tokens reads, in a shape it does not expect, never
	// costs the index, kill or headless the thread's identity
	odd, err := Decode([]byte(metaLine(
		`{"id":"t1","thread_source":"subagent","cwd":7,"agent_path":null,"context_window":3,"timestamp":{}}`)))
	if err != nil || odd.ID != "t1" || odd.Kind != Subagent || odd.CWD != "" || odd.ContextWindow.WindowID != "" {
		t.Fatalf("odd-typed extras = %+v, %v; want the identity kept and the extras absent", odd, err)
	}
}

// One malformed line costs only itself; a prefix with no session_meta but a
// damaged line is named unreadable, never the absence ErrNoSessionMeta.
func TestReadHeaderBoundsAndDamage(t *testing.T) {
	const turn = `{"type":"turn_context"}` + "\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "rollout.jsonl")
	for _, content := range []string{
		strings.Repeat(`{"type":"response_item"}`+"\n", 20) + `{"type":"session_meta","source":"cli"}`,
		strings.Repeat("x", 1024*1024+1),
	} {
		writeFile(t, path, content)
		if _, err := ReadHeader(path); err == nil {
			t.Fatal("accepted metadata beyond the bounded prefix")
		}
	}
	writeFile(t, path, turn)
	if _, err := ReadHeader(path); !errors.Is(err, ErrNoSessionMeta) {
		t.Fatalf("ReadHeader err = %v, want ErrNoSessionMeta", err)
	}
	if _, err := ReadHeader(filepath.Join(dir, "missing.jsonl")); err == nil || errors.Is(err, ErrNoSessionMeta) {
		t.Fatalf("a missing file read as %v; want an open error, never ErrNoSessionMeta", err)
	}
	writeFile(t, path, "{not json\n"+metaLine(`{"id":"thread-1","source":"cli"}`))
	header, err := ReadHeader(path)
	if err != nil || header.ID != "thread-1" || header.Kind != User {
		t.Fatalf("ReadHeader past a malformed line = %+v, %v; want thread-1", header, err)
	}
	writeFile(t, path, "{not json\n"+turn)
	_, err = ReadHeader(path)
	want := "decode rollout metadata: no session_meta among the readable lines of " + path +
		", 1 malformed line(s) skipped, the first: invalid character 'n' looking for beginning of object key string"
	if err == nil || err.Error() != want || errors.Is(err, ErrNoSessionMeta) {
		t.Fatalf("ReadHeader(damaged) error = %v, want %q and not ErrNoSessionMeta", err, want)
	}
}
