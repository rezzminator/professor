package hookentry

import (
	"encoding/json"
	"fmt"
	"io"
)

// readHookPayload reads one hook payload and decodes it as a T; ok false means
// the caller fails open (exit 0), its stderr line already written after name.
// An empty read is silent where quietEmpty, else a decode error.
func readHookPayload[T any](
	name string,
	input io.Reader,
	stderr io.Writer,
	quietEmpty bool,
) (hook T, raw []byte, ok bool) {
	raw, err := io.ReadAll(input)
	if err != nil {
		fmt.Fprintf(stderr, "%s: read hook payload (fail-open): %v\n", name, err)
		return hook, raw, false
	}
	if quietEmpty && len(raw) == 0 {
		return hook, raw, false
	}
	if err := json.Unmarshal(raw, &hook); err != nil {
		fmt.Fprintf(stderr, "%s: decode hook payload (fail-open): %v\n", name, err)
		return hook, raw, false
	}
	return hook, raw, true
}

// writeDeny writes reason as a PreToolUse deny and returns the exit code: 1
// when the write fails, its error on stderr after name unless name is empty.
func writeDeny(name string, stdout, stderr io.Writer, reason string) int {
	err := json.NewEncoder(stdout).Encode(map[string]any{"hookSpecificOutput": map[string]any{
		"hookEventName": preToolUseEvent, "permissionDecision": "deny", "permissionDecisionReason": reason,
	}})
	if err == nil {
		return 0
	}
	if name != "" {
		fmt.Fprintf(stderr, "%s: write deny: %v\n", name, err)
	}
	return 1
}
