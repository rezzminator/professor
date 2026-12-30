package gather

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// The session Herdr's omp integration names by its file is the chat that file holds; any other file is an error,
// never a chat, and another integration's claim is none of omp's.
func TestHerdrOMPChatReadsTheSessionFile(t *testing.T) {
	root := t.TempDir()
	chat := ompFile(root, "-orchard", ompOne)
	claim := func(source, kind, value string) string {
		raw, err := json.Marshal(map[string]string{"source": source, "agent": "omp", "kind": kind, "value": value})
		must(t, err)
		return string(raw)
	}
	for _, test := range []struct {
		name, claim, want string
		fails             bool
	}{
		{name: "a chat's file", claim: claim("herdr:omp", "path", chat), want: ompOne},
		{name: "an id", claim: claim("herdr:omp", "id", ompTwo), want: ompTwo},
		{
			name: "a sub-agent's file", fails: true,
			claim: claim("herdr:omp", "path", filepath.Join(filepath.Dir(chat), "x", filepath.Base(chat))),
		},
		{name: "a file of another directory", claim: claim("herdr:omp", "path", ompFile(t.TempDir(), "-orchard", ompOne)), fails: true},
		{name: "a file that is no session", claim: claim("herdr:omp", "path", filepath.Join(filepath.Dir(chat), "notes.jsonl")), fails: true},
		{name: "an unknown kind", claim: claim("herdr:omp", "future", ompOne), fails: true},
		{name: "no value", claim: claim("herdr:omp", "path", ""), fails: true},
		{name: "no JSON", claim: `{`, fails: true},
		{name: "another integration's", claim: claim("herdr:claude", "id", ompOne)},
		{name: "none", claim: "null"},
		{name: "left out"},
	} {
		got, err := HerdrOMPChat(json.RawMessage(test.claim), []string{root})
		if got != test.want || (err != nil) != test.fails {
			t.Errorf("%s: chat %q, error %v; want %q, an error %t", test.name, got, err, test.want, test.fails)
		}
	}
}
