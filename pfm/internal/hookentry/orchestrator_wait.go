package hookentry

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

type orchestratorWaitHookInput struct {
	AgentType string `json:"agent_type"`
	ToolName  string `json:"tool_name"`
	ToolInput struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

const orchestratorWaitReason = "Waiting needs no command. End your message with one line and no tool call: while an agent you spawned is still running you do not return, and its return wakes you."

const orchestratorWaitReturnWatchReason = "A sub-agent's return needs no watcher. End your message with one line and no tool call: its completion notice wakes you."

// orchestratorWaitAgents is the one set of loops the hook judges, by the
// payload's exact agent_type: every other loop, the main chat (no
// agent_type) included, exits 0 silently. The hook rides every launch
// (claudelaunch.HookJobs) because a plugin agent's frontmatter hooks
// never load.
var orchestratorWaitAgents = map[string]bool{"flights:speccer": true}

var (
	// orchestratorWaitFileLoop matches a polling loop on a file's existence:
	// "until [ -s F ]", "while [ ! -f F ]", "until test -e F".
	orchestratorWaitFileLoop = lazyregexp.MustCompile(`\b(until|while)\s+(!\s*)?(\[\[?|test)\s+(!\s*)?-[sfe]\s`)
	// orchestratorWaitReturnsDir matches a path segment that is exactly
	// "returns", never one that merely ends in it ("acme-returns/").
	orchestratorWaitReturnsDir = lazyregexp.MustCompile(`(^|[\s/'"=:])returns/`)
	orchestratorWaitEchoPrintf = lazyregexp.MustCompile(`^(echo|printf)(\s.*)?$`)
	orchestratorWaitForbidden  = lazyregexp.MustCompile("[><|;&$`\n]")
	orchestratorWaitSleep      = lazyregexp.MustCompile(`^sleep\s+\d+(\.\d+)?[smh]?$`)
)

// OrchestratorWait is the fail-open PreToolUse hook. For an agent in
// orchestratorWaitAgents it denies a Bash call
// whose whole command only waits (a no-op: echo/printf with plain literal
// arguments, "true", ":", or "sleep N"), so an orchestrator agent ends its
// message instead of burning a call on a command that changes nothing. It
// also denies a file-existence polling loop over a "returns/" path: a
// sub-agent's completion notice wakes its parent, so that loop watches for
// nothing.
func OrchestratorWait(input io.Reader, stdout, stderr io.Writer) int {
	raw, err := io.ReadAll(input)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal orchestrator-wait: read hook payload (fail-open): %v\n", err)
		return 0
	}
	if len(raw) == 0 {
		return 0
	}
	var hook orchestratorWaitHookInput
	if err := json.Unmarshal(raw, &hook); err != nil {
		fmt.Fprintf(stderr, "pfm internal orchestrator-wait: decode hook payload (fail-open): %v\n", err)
		return 0
	}
	if hook.ToolName != bashTool || !orchestratorWaitAgents[hook.AgentType] {
		return 0
	}
	reason := orchestratorWaitReason
	switch {
	case isReturnFileWatch(hook.ToolInput.Command):
		reason = orchestratorWaitReturnWatchReason
	case !isNoOpWaitCommand(hook.ToolInput.Command):
		return 0
	}
	if err := json.NewEncoder(stdout).Encode(preToolUseDenyResponse(reason)); err != nil {
		return 1
	}
	return 0
}

// isReturnFileWatch reports whether the command polls a file's existence with
// an until/while loop and names a path with a "returns" directory segment.
func isReturnFileWatch(command string) bool {
	return orchestratorWaitReturnsDir.MatchString(command) && orchestratorWaitFileLoop.MatchString(command)
}

// isNoOpWaitCommand reports whether the whole trimmed command is one simple
// command that only waits: echo/printf with plain literal arguments (no
// redirection, pipe, command separator, substitution, backtick or newline
// anywhere in the command), "true", ":", or "sleep N" (digits with an
// optional decimal and an optional s/m/h suffix). Anything else — including
// a second command chained on, a redirect, or a loop around a sleep — is not
// a no-op and is left alone.
func isNoOpWaitCommand(command string) bool {
	trimmed := strings.TrimSpace(command)
	switch trimmed {
	case "true", ":":
		return true
	}
	if orchestratorWaitSleep.MatchString(trimmed) {
		return true
	}
	return orchestratorWaitEchoPrintf.MatchString(trimmed) && !orchestratorWaitForbidden.MatchString(trimmed)
}
