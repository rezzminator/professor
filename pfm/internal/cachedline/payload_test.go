package cachedline

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestKeyNamesTheChatItsWidthItsAccountAndItsPane(t *testing.T) {
	const chat = `{"session_id":"s","transcript_path":"/t"}`
	seen := map[string]string{}
	for _, tc := range []struct {
		name, raw string
		env       map[string]string
		none      bool
		same      string
	}{
		{name: "session id", raw: chat},
		{name: "transcript path alone", raw: `{"transcript_path":"/t"}`},
		{name: "session wins over transcript", raw: `{"session_id":"s","transcript_path":"/other"}`, same: "session id"},
		{name: "an input no render reads", raw: chat, env: map[string]string{"LINES": "9"}, same: "session id"},
		{name: "width", raw: chat, env: map[string]string{"COLUMNS": "80"}},
		{name: "account", raw: chat, env: map[string]string{"CLAUDE_CONFIG_DIR": "/a/1"}},
		{name: "another account", raw: chat, env: map[string]string{"CLAUDE_CONFIG_DIR": "/a/2"}},
		{name: "tmux server", raw: chat, env: map[string]string{"TMUX": "/tmp/tmux-1/cc-a,1,0"}},
		{name: "tmux pane", raw: chat, env: map[string]string{"TMUX": "/tmp/tmux-1/cc-a,1,0", "TMUX_PANE": "%1"}},
		{name: "herdr socket", raw: chat, env: map[string]string{"HERDR_SOCKET_PATH": "/h/s.sock"}},
		{name: "herdr pane", raw: chat, env: map[string]string{"HERDR_SOCKET_PATH": "/h/s.sock", "HERDR_PANE_ID": "p1"}},
		{name: "neither", raw: `{"model":{}}`, none: true},
		{name: "not json", raw: `{`, none: true},
	} {
		key := Key([]byte(tc.raw), &paths.MapEnv{Values: tc.env})
		if tc.none != (key == "") || !tc.none && len(key) != 32 {
			t.Errorf("%s: key %q", tc.name, key)
		}
		if held := seen[key]; !tc.none && held != tc.same {
			t.Errorf("%s: key shared with %q, want %q", tc.name, held, tc.same)
		}
		if tc.same == "" {
			seen[key] = tc.name
		}
	}
}

func TestSessionOfReadsWhatIsRecorded(t *testing.T) {
	for _, tc := range []struct {
		raw, id string
		record  SessionRecord
	}{
		{raw: `{"session_id":" s ","model":{"id":" m "},"effort":{"level":" high "}}`, id: "s", record: SessionRecord{Level: "high", Model: "m"}},
		{raw: `{"transcript_path":"/p/abc.jsonl","model":{"id":"m"}}`, id: "abc", record: SessionRecord{Model: "m"}},
		{raw: `{"model":{"id":"m"}}`, record: SessionRecord{Model: "m"}},
		{raw: `{`},
		{raw: ``},
	} {
		if id, record := SessionOf([]byte(tc.raw)); id != tc.id || record != tc.record {
			t.Errorf("SessionOf(%q) = %q, %+v; want %q, %+v", tc.raw, id, record, tc.id, tc.record)
		}
	}
	encoded, err := SessionRecord{Level: "high", Model: "m"}.Encoded()
	if err != nil || string(encoded) != "{\"level\":\"high\",\"model\":\"m\"}\n" {
		t.Errorf("Encoded = %q, %v", encoded, err)
	}
}
