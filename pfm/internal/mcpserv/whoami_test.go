package mcpserv

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// TestChatWhoamiReportsIdentityOrStatesItsAbsence covers chat.sh:482-484 over
// MCP: inside tmux the answer is this chat's own session name; outside it, the
// absence is stated rather than guessed.
func TestChatWhoamiReportsIdentityOrStatesItsAbsence(t *testing.T) {
	setupBackendPaths(t)
	t.Setenv("TMUX", "")
	t.Setenv(resolve.ClaudeSessionEnv, "")
	t.Setenv(resolve.CodexThreadEnv, "")
	service := newFixtureService(t)
	defer func() {
		if err := service.Close(); err != nil {
			t.Errorf("close service: %v", err)
		}
	}()
	client := connectInMemory(t, service.Server())
	output := callTool[WhoamiOutput](
		t,
		client.clientSession,
		"whoami",
		WhoamiInput{},
	)
	if output.Status != "not_found" ||
		output.Message != "ERROR: this process is not inside a pfm chat: no live tmux pane or Herdr pane holds it" {
		t.Fatalf("whoami outside tmux = %+v", output)
	}
	if output.Session != "" {
		t.Fatalf("whoami invented a session: %+v", output)
	}
}
