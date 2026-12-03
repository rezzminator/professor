package mockengine

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/exitclose"
)

// TestClaudeRecordKeysAreClaudeCodes pins the wire keys of the records only
// some beats write: the automatic title and the synthetic API-error reply.
func TestClaudeRecordKeysAreClaudeCodes(t *testing.T) {
	cases := []struct {
		record claudeRecord
		want   string
	}{
		{
			record: claudeRecord{Type: claudeAITitle, AITitle: "Fixing the hinge", SessionID: "s1"},
			want:   `{"type":"ai-title","sessionId":"s1","isSidechain":false,"aiTitle":"Fixing the hinge"}`,
		},
		{
			record: claudeRecord{Type: roleAssistant, SessionID: "s1", IsAPIErrorMessage: true, Error: "rate_limit"},
			want:   `{"type":"assistant","sessionId":"s1","isSidechain":false,"isApiErrorMessage":true,"error":"rate_limit"}`,
		},
	}
	for _, tc := range cases {
		encoded, err := json.Marshal(tc.record)
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded) != tc.want {
			t.Errorf("record = %s, want %s", encoded, tc.want)
		}
	}
}

// TestClaudeRecordHistoryIsReadAsPfmReadsIt: the prompts the fake types land
// in the account's history.jsonl where pfm's exit-close reader finds the
// session's last one, another session's later prompt never counting.
func TestClaudeRecordHistoryIsReadAsPfmReadsIt(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prompts []string
		want    bool
	}{
		{name: "exit d closes", prompts: []string{"hello", "/exit d"}, want: true},
		{name: "plain exit keeps the shell", prompts: []string{"/exit d", "/exit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			session := &claudeSession{proc: &process{cwd: dir}, configDir: dir, sessionID: "s1"}
			other := &claudeSession{proc: &process{cwd: dir}, configDir: dir, sessionID: "s2"}
			for _, prompt := range tc.prompts {
				if err := session.recordHistory(prompt); err != nil {
					t.Fatal(err)
				}
			}
			if err := other.recordHistory("/exit d"); err != nil {
				t.Fatal(err)
			}
			if got, err := exitclose.HistoryAsksClose(dir, "s1", time.Time{}); err != nil || got != tc.want {
				t.Fatalf("HistoryAsksClose(%s) = %t, %v; want %t", dir, got, err, tc.want)
			}
		})
	}
}
