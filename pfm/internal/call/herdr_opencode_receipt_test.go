package call

import (
	"strings"
	"testing"
)

// herdrOpenCodeReceiptCases judge what the transcript says once Enter is
// pressed: the message is there, held QUEUED, drawn late, or missing.
func herdrOpenCodeReceiptCases(t *testing.T) []herdrRawCase {
	t.Helper()
	tool, _ := openCodeScreen(t, "tool_running")
	queued, _ := openCodeScreen(t, "tool_queued")
	lines, _ := openCodeScreen(t, "multiline_queued")
	brief := strings.Repeat("a row above\n", 80) + "the last row of the brief"
	return []herdrRawCase{
		{
			name: "opencode-queued-mid-tool", body: "typed while tool runs", before: tool, after: queued,
			wantPayload: "typed while tool runs", wantTyped: true, wantStatus: statusQueued,
			wantMessage: `queued into "w1:p2" — OpenCode is mid-turn and shows the message QUEUED; ` +
				"the model reads it once, when its current step ends",
		},
		{
			name: "opencode-queued-over-several-rows", body: "multi one\nmulti two\nmulti three\nmulti four",
			before: tool, after: lines, wantTyped: true, wantStatus: statusQueued,
			wantPayload: "multi one\nmulti two\nmulti three\nmulti four",
		},
		{
			name:        "opencode-taller-than-the-window",
			body:        brief,
			before:      openCodeTestScreen(""),
			after:       "  ┃  a row above\n  ┃  the last row of the brief\n\n" + openCodeTestScreen(""),
			wantPayload: brief,
			wantTyped:   true,
		},
		{
			// Neither end of the message is on screen: the store alone took it.
			name: "opencode-only-its-middle-shown", body: brief, wantPayload: brief, wantTyped: true, stored: "gains",
			before: openCodeTestScreen(""), after: "  ┃  a row above\n\n" + openCodeTestScreen(""),
		},
		{
			name:        "opencode-stored-before-the-call",
			body:        brief,
			wantPayload: brief, // unsigned, so the chat holds the very text pasted
			wantTyped:   true,
			stored:      "held",
			wantCode:    CodeUndelivered,
			before:      openCodeTestScreen(""),
			after:       "  ┃  a row above\n\n" + openCodeTestScreen(""),
		},
		{
			name: "opencode-same-message-scrolled-off", body: "status?", wantPayload: "status?", wantTyped: true,
			before: "  ┃  status?\n\n  all green\n\n" + openCodeTestScreen(""),
			after:  "  all green\n\n  ┃  status?\n\n" + openCodeTestScreen(""),
		},
		{
			name: "opencode-drawn-late", body: "status?", wantPayload: "status?", wantTyped: true, drawnLate: true,
			before: openCodeTestScreen(""), after: "  ┃  status?\n\n" + openCodeTestScreen(""),
		},
		{
			name:        "opencode-landed-mid-turn-without-badge",
			body:        "RUNTOOL now",
			before:      tool,
			after:       "  RUNTOOL now\n" + tool,
			wantPayload: "RUNTOOL now",
			wantTyped:   true,
			wantMessage: `called LIVE into "w1:p2" — Herdr raw composer confirmed`,
		},
		{
			// Only the footer changed: an old copy of the message is no receipt.
			name: "opencode-old-copy-footer-redrawn", body: "status?", wantPayload: "status?",
			wantTyped: true, wantCode: CodeUndelivered,
			before: "  ┃  status?\n\n" + openCodeTestScreen(""),
			after:  "  ┃  status?\n\n" + openCodeTestScreen("") + "  12% used",
		},
		{
			// A permission prompt takes the box's place once the turn starts.
			name: "opencode-permission-right-after", body: "one\ntwo", wantPayload: "one\ntwo", wantTyped: true,
			before: openCodeTestScreen(""),
			after:  "  ┃  one\n  ┃  two\n\n  ┃\n  ┃  △ Permission required\n  ┃  Allow once  Reject",
		},
		{
			name: "opencode-no-receipt", body: "R2", wantTyped: true, wantCode: CodeUndelivered,
			before: openCodeTestScreen(""), after: openCodeTestScreen(""),
		},
	}
}
