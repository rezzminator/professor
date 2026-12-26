package obs

import (
	"errors"
	"strings"
	"testing"
)

func TestRecoveredNamesTheLabelTypeAndBoundedMessage(t *testing.T) {
	for _, row := range []struct {
		label string
		value any
		want  string
	}{
		{"tool call", errors.New("index out of range [3] with length 2"), "panic in tool call: *errors.errorString: index out of range [3] with length 2"},
		{"tool huge", strings.Repeat("x", MaxValueBytes+500), "panic in tool huge: string: {2048×x}…(truncated 500 bytes)"},
		// The text is client-visible (an MCP tool error): a secret never reaches it.
		{
			"tool call", errors.New("Bearer sk-ant-api03-PLANTEDPANICSECRET"),
			"panic in tool call: *errors.errorString: <redacted>",
		},
	} {
		if got := runs(Recovered(row.label, row.value).Error()); got != row.want {
			t.Errorf("Recovered(%q) = %q, want %q", row.label, got, row.want)
		}
	}
}
