package statusline

import (
	"bytes"
	"testing"
)

const effortSession = "sess-effort"

func recordMainLine(t *testing.T, sidDir, model, level string) {
	t.Helper()
	var warn bytes.Buffer
	RecordSession([]byte(`{"session_id":"`+effortSession+`","model":{"id":`+jsonText(model)+`},`+
		`"effort":{"level":`+jsonText(level)+`},"context_window":{"used_percentage":12}}`), sidDir, &warn)
	if warn.Len() != 0 {
		t.Fatalf("RecordSession warned: %q", warn.String())
	}
}

func TestRecordSessionRecordsTheMainLineEffort(t *testing.T) {
	sidDir := t.TempDir()
	recordMainLine(t, sidDir, "claude-opus-5-5[1m]", "high")
	got, err := ReadSession(sidDir, effortSession)
	if err != nil || got != (SessionRecord{Level: "high", Model: "claude-opus-5-5[1m]"}) {
		t.Fatalf("recorded effort = %+v err=%v, want high for claude-opus-5-5[1m]", got, err)
	}
}
