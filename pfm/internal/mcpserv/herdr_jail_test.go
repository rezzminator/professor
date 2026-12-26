//go:build jail

package mcpserv

import (
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestHerdrCodexThreadMetaSignsCallAndWhoami(t *testing.T) {
	testjail.TmuxServer(t)
	service := metadataIdentityService(t)
	verbs := service.backend.chat.(*fakeChatVerbs)
	row := &verbs.listed.Rows[0]
	row.Backend = "herdr"
	row.SeatID = "seat-cx"
	row.HerdrWorkspace = "w7"
	row.Socket = "/jail/native/herdr.sock"
	row.PaneID = "w7:pW"
	client := connectInMemory(t, service.Server())
	meta := mcp.Meta{"threadId": "thread-a"}
	whoami := callToolWithMeta[WhoamiOutput](t, client.clientSession, "whoami", meta, WhoamiInput{})
	if whoami.Status != "ok" || whoami.SocketPath != row.Socket || whoami.Pane != row.PaneID ||
		whoami.ID != row.ID || whoami.Engine != "cx" {
		t.Fatalf("native whoami = %+v", whoami)
	}
	raw := callToolWithMeta[ResolveOutput](t, client.clientSession, "resolve", meta, ResolveInput{
		Kind: "session", Name: "%2",
	})
	if raw.Code == 0 || raw.SocketPath != "" || !strings.Contains(raw.Candidates, "Herdr") {
		t.Errorf("native caller resolved a tmux-only raw pane: %+v", raw)
	}
	output := callToolWithMeta[CallOutput](t, client.clientSession, "call", meta, CallInput{
		Target: "busy-session", Message: "native caller signature",
	})
	want := []fakeCall{{"busy-session", chat.CallSender{Session: "thread-a"}}}
	if output.Code != 0 || !reflect.DeepEqual(verbs.calls, want) {
		t.Fatalf("native caller's call = %+v, sent as %+v; want %+v", output, verbs.calls, want)
	}
}
