package mcpserv

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
)

// TestMCPUnsignedRefusalNamesAnMCPReachableRemedy pins the actual field
// failure: nine `call` tool calls over the shared HTTP daemon, an explicit
// (non-self) target, every one refused because the daemon derived no sender
// of its own. call/refusal.go's wording tells the reader to set an
// environment variable or pass --allow-unsigned — neither reachable from an
// MCP tool call — and blames a detached process chain that never happened
// here. The MCP surface must replace that remedy with one the caller can
// actually act on, and must drop the impossible instructions entirely.
func TestMCPUnsignedRefusalNamesAnMCPReachableRemedy(t *testing.T) {
	t.Parallel()
	service := newService("test", &backend{
		chat:                 &fakeChatVerbs{called: pfmcall.RefuseUnsigned()},
		allowAmbientIdentity: false,
	})
	_, output, err := service.chatCall(
		context.Background(),
		nil,
		CallInput{Target: "some-explicit-session", Message: "hello"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := output.Message, "refusing to send an UNSIGNED message: this process derived no identity of its own, so the recipient would be asked to act on an instruction from nobody. MCP request has no _meta.threadId, and this server is pfm's shared HTTP daemon (one process serving every chat on the machine), so it cannot derive who is calling: Claude Code does not attach per-call caller identity over this transport. Run the equivalent `pfm chat ...` command from the chat's own shell instead — that process IS the chat. A Codex chat should resolve automatically; if it does not, its MCP client is not attaching _meta.threadId to this call."; got != want {
		t.Fatalf("call message = %q, want %q", got, want)
	}
}

// TestMCPSelfRefusalNamesAnMCPReachableRemedy covers the earlier self-target
// refusal path (whoami with no _meta.threadId, ambient identity
// disabled): the config-fact wording the daemon used to return told the
// reader nothing they could do about it.
func TestMCPSelfRefusalNamesAnMCPReachableRemedy(t *testing.T) {
	t.Parallel()
	service := newService("test", &backend{allowAmbientIdentity: false})
	_, output, err := service.chatWhoami(context.Background(), nil, WhoamiInput{})
	if err != nil {
		t.Fatal(err)
	}
	if output.Status != "not_found" {
		t.Fatalf("whoami status = %q, want not_found", output.Status)
	}
	if !strings.Contains(output.Message, "pfm chat") {
		t.Fatalf("whoami message names no MCP-reachable remedy: %q", output.Message)
	}
}

// TestMCPUnsignedRefusalNamesTheFailedCallerBinding pins that a request which
// carried its own identity (_meta.threadId) that failed to bind says so: the
// refusal names the binding's reason, never only "no identity of its own".
func TestMCPUnsignedRefusalNamesTheFailedCallerBinding(t *testing.T) {
	t.Parallel()
	service := newService("test", &backend{
		chat:                 &fakeChatVerbs{called: pfmcall.RefuseUnsigned()},
		allowAmbientIdentity: false,
	})
	request := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Meta: mcp.Meta{"threadId": "thread-gone"}}}
	_, output, err := service.chatCall(
		context.Background(),
		request,
		CallInput{Target: "some-explicit-session", Message: "hello"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := output.Message, "refusing to send an UNSIGNED message: this process derived no identity of its own, so the recipient would be asked to act on an instruction from nobody. MCP request has no _meta.threadId, and this server is pfm's shared HTTP daemon (one process serving every chat on the machine), so it cannot derive who is calling: Claude Code does not attach per-call caller identity over this transport. Run the equivalent `pfm chat ...` command from the chat's own shell instead — that process IS the chat. A Codex chat should resolve automatically; if it does not, its MCP client is not attaching _meta.threadId to this call. The request's own caller identity did not bind: ERROR: this process is not inside a pfm chat: no live tmux pane or Herdr pane holds it: no live Codex seat holds thread thread-gone"; got != want {
		t.Fatalf("call message = %q, want %q", got, want)
	}
}
