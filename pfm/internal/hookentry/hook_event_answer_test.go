package hookentry

import "testing"

func TestHookEventAnswersWhatItsMembersAnswer(t *testing.T) {
	const (
		bash   = `{"tool_name":"Bash"}`
		denyA  = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no <A>"}}` + "\n"
		denyB  = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no B"}}` + "\n"
		askB   = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"sure?"}}`
		allowB = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"ls"}}}`
		block  = `{"decision":"block","reason":"scheduled","hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}` + "\n"
		epic   = `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","additionalContext":"the manifest"}}` + "\n"
	)
	for _, tc := range []struct {
		name, event, payload string
		members              []hookFixture
		code                 int
		stdout, stderr       string
	}{
		{"all silent", "PreToolUse", bash, []hookFixture{{}, {}}, 0, "", ""},
		{"one speaker is verbatim", "PreToolUse", bash, []hookFixture{{}, {stdout: denyA}}, 0, denyA, ""},
		{"a warning beside a deny", "PreToolUse", bash, []hookFixture{{stderr: "w\n"}, {stdout: denyA}}, 0, denyA, "w\n"},
		{
			"two denies keep both reasons", "PreToolUse", bash,
			[]hookFixture{{stdout: denyA}, {stdout: denyB}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no <A>\n\nno B"}}` + "\n",
			"",
		},
		{
			"a deny outranks an ask and an allow, whose other field stays", "PreToolUse", bash,
			[]hookFixture{{stdout: allowB}, {stdout: denyB}, {stdout: askB}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no B","updatedInput":{"command":"ls"}}}` + "\n",
			"",
		},
		{
			"a failing member leaves the deny", "PreToolUse", bash,
			[]hookFixture{{code: 1, stderr: "broken\n"}, {stdout: denyB}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no B"},"systemMessage":"broken"}` + "\n",
			"broken\n",
		},
		{
			"an exit-2 member beside a failing one", "PreToolUse", bash,
			[]hookFixture{{code: 1, stderr: "broken\n"}, {code: 2, stderr: "stop\n"}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"stop"},"systemMessage":"broken"}` + "\n",
			"broken\nstop\n",
		},
		{
			"a hung prompt member is left at the prompt's deadline", "UserPromptSubmit", `{"prompt":"x"}`,
			[]hookFixture{{hangs: true}, {stdout: epic}},
			0,
			`{"hookSpecificOutput":{"additionalContext":"the manifest","hookEventName":"UserPromptSubmit"},"systemMessage":"pfm hook m0: no answer after 25s, left behind (fail-open)"}` + "\n",
			"pfm hook m0: no answer after 25s, left behind (fail-open)\n",
		},
		{"a failing member alone", "PreToolUse", bash, []hookFixture{{code: 3, stderr: "broken\n"}, {}}, 3, "", "broken\n"},
		{
			"a hung member leaves the deny", "PreToolUse", bash,
			[]hookFixture{{hangs: true}, {stdout: denyB}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no B"},"systemMessage":"pfm hook m0: no answer after 9m55s, left behind (fail-open)"}` + "\n",
			"pfm hook m0: no answer after 9m55s, left behind (fail-open)\n",
		},
		{
			"an exit-2 member blocks with its reason alone", "PreToolUse", bash,
			[]hookFixture{{stderr: "noise\n"}, {code: 2, stderr: "stop\n"}},
			2, "", "stop\n",
		},
		{
			"an exit-2 member beside a deny", "PreToolUse", bash,
			[]hookFixture{{code: 2, stderr: "stop\n"}, {stdout: denyB}},
			0,
			`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"stop\n\nno B"}}` + "\n",
			"stop\n",
		},
		{
			"the matcher and the async mark choose", "PreToolUse", `{"tool_name":"Write"}`,
			[]hookFixture{{matcher: "Bash", stdout: denyA}, {async: true, stdout: denyA}, {matcher: "Edit|Write", stdout: denyB}},
			0, denyB, "",
		},
		{"nothing selected", "PreToolUse", `{"tool_name":"Writer"}`, []hookFixture{{matcher: "Edit|Write", stdout: denyB}}, 0, "", ""},
		{
			"an undecodable payload reaches every member", "PreToolUse", `{"tool`,
			[]hookFixture{{matcher: "Bash", stderr: "a\n"}, {matcher: "Write", stderr: "b\n"}},
			0, "", "a\nb\n",
		},
		{"a start source", "SessionStart", `{"source":"resume"}`, []hookFixture{{matcher: "clear", stdout: "c"}, {matcher: "resume", stdout: "r"}}, 0, "r", ""},
		{"an agent type", "SubagentStart", `{"agent_type":"rr"}`, []hookFixture{{matcher: "rr|rr-pro", stdout: "dir"}, {}}, 0, "dir", ""},
		{"an end reason", "SessionEnd", `{"reason":"clear"}`, []hookFixture{{matcher: "logout", stdout: "l"}, {matcher: "clear", stdout: "c"}}, 0, "c", ""},
		{
			"plain text and JSON contexts join whole", "UserPromptSubmit", `{"prompt":"x"}`,
			[]hookFixture{{stdout: "usage 90%\n"}, {stdout: epic}},
			0,
			`{"hookSpecificOutput":{"additionalContext":"usage 90%\n\nthe manifest","hookEventName":"UserPromptSubmit"}}` + "\n", "",
		},
		{
			"a block keeps its reason beside a context", "UserPromptSubmit", `{"prompt":"x"}`,
			[]hookFixture{{stdout: epic}, {stdout: block}},
			0,
			`{"decision":"block","hookSpecificOutput":{"additionalContext":"the manifest","hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true},"reason":"scheduled"}` + "\n",
			"",
		},
		{
			"an exit-2 member beside a context", "UserPromptSubmit", `{"prompt":"x"}`,
			[]hookFixture{{stdout: "usage 90%\n"}, {code: 2, stderr: "too late\n"}},
			0,
			`{"decision":"block","hookSpecificOutput":{"additionalContext":"usage 90%","hookEventName":"UserPromptSubmit"},"reason":"too late"}` + "\n",
			"too late\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, stdout, stderr := runHookEvent(t, tc.event, tc.payload, tc.members)
			if code != tc.code || stdout != tc.stdout || stderr != tc.stderr {
				t.Fatalf("answer = %d\n%q\n%q\nwant %d\n%q\n%q", code, stdout, stderr, tc.code, tc.stdout, tc.stderr)
			}
		})
	}
}
