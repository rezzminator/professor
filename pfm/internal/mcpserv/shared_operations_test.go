package mcpserv

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestChatLSAdaptTheTypedVerbs pins MCP's half of ls: each maps its input onto the verb's typed request, applies
// the tool's payload contract, and projects the answer onto the wire — no
// callback into package main, no second implementation of the verb.
func TestChatLSAdaptTheTypedVerbs(t *testing.T) {
	t.Parallel()
	live := chatrouter.Listed{
		SessionID: "thread-a", Engine: pfmengine.Codex, Session: "cx-a", State: headless.StateWorking,
		Directory: "/work/alpha", Home: "/homes/two", Presence: "w6:p2 .professor idle pfm-1",
		Seat: chat.CallTarget{Backend: "tmux", SocketPath: "/sock/cx-a", Pane: "%1"},
	}
	hidden := chatrouter.Listed{
		ChatID: "claude-b", Engine: pfmengine.Claude, Directory: "/work/alpha", Killed: true, Presence: "not in herdr",
	}
	elsewhere := chatrouter.Listed{SessionID: "other", Engine: pfmengine.Claude, Directory: "/work/beta"}
	verbs := &fakeChatVerbs{chats: []chatrouter.Chats{
		{Rows: []chatrouter.Listed{live, elsewhere}, KilledCount: 1},
		{Rows: []chatrouter.Listed{hidden}},
	}}
	service := newService(
		"test",
		&backend{chat: verbs, codexAccounts: []pfmconfig.CodexAccount{{ID: 2, Home: "/homes/two"}}},
	)
	ctx := context.Background()

	_, ls, err := service.chatLS(ctx, nil, LSInput{All: true, Project: "alpha", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if want := []chatrouter.ChatsRequest{{Ended: true}, {Killed: true}}; !reflect.DeepEqual(verbs.chatsAsked, want) {
		t.Fatalf("Chats calls = %+v, want %+v", verbs.chatsAsked, want)
	}
	if ls.Count != 2 || ls.Matched != 2 || ls.Truncated || ls.KilledCount != 1 || ls.Filter != "alpha" {
		t.Fatalf("ls counts = %+v", ls)
	}
	first, second := ls.Rows[0], ls.Rows[1]
	want := ChatRow{
		Session: "cx-a", ID: "thread-a", Engine: pfmengine.Codex, State: "working", Dir: "/work/alpha",
		Project: "alpha", Account: 2, Kind: compose.LiveCodex.String(), Socket: "cx-a", Pane: "%1",
		Herdr: "w6:p2 .professor idle pfm-1",
	}
	if first != want {
		t.Fatalf("live row = %+v, want %+v", first, want)
	}
	if second.Session != "claude-b" || !second.Killed || second.Herdr != "not in herdr" {
		t.Fatalf("killed row = %+v, want its chat id as the session", second)
	}
	// One row past the limit is counted and cut.
	verbs.chatsAsked = nil
	if _, ls, err = service.chatLS(ctx, nil, LSInput{Limit: 1}); err != nil || ls.Count != 1 || ls.Matched != 2 ||
		!ls.Truncated {
		t.Fatalf("limited ls = %+v, %v; want 1 of 2, truncated", ls, err)
	}
	encoded, err := json.Marshal(first)
	if err != nil || !strings.Contains(string(encoded), `"herdr":"w6:p2 .professor idle pfm-1"`) {
		t.Fatalf("live row JSON = %s, %v, want the herdr field", encoded, err)
	}
}

// TestChatLSRefuseBadInputBeforeTheVerb pins the entry validation:
// contradictory or out-of-range input is refused without reaching the verb,
// and a server built without its verb layer says so instead of answering empty.
func TestChatLSRefuseBadInputBeforeTheVerb(t *testing.T) {
	t.Parallel()
	verbs := &fakeChatVerbs{}
	service := newService("test", &backend{chat: verbs})
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"ls all+killed": func() error { _, _, err := service.chatLS(ctx, nil, LSInput{All: true, Killed: true}); return err },
		"ls limit":      func() error { _, _, err := service.chatLS(ctx, nil, LSInput{Limit: maxChatLSLimit + 1}); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if len(verbs.chatsAsked) != 0 {
		t.Fatalf("a refused input reached the verb: %+v", verbs)
	}
	unwired := newService("test", &backend{})
	for name, call := range map[string]func() error{
		"ls": func() error { _, _, err := unwired.chatLS(ctx, nil, LSInput{}); return err },
	} {
		if err := call(); err == nil || err.Error() != "ls verb is not configured" {
			t.Errorf("%s without verbs error = %v", name, err)
		}
	}
}

func TestChatMCPDispatchesStatefulActionsInProcess(t *testing.T) {
	setupBackendPaths(t)
	resolved, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	service, err := NewConfigured("test", nil, Runtime{
		Store: memoryStore(t),
		Paths: resolved,
		Dispatch: func(_ context.Context, args []string, _, _ io.Writer) int {
			got = append(got, filepath.Join(args...))
			return 0
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := service.Close(); err != nil {
			t.Errorf("close service: %v", err)
		}
	}()

	if _, _, err := service.chatName(context.Background(), nil, NameInput{
		Target: "target", Name: "new name",
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"chat/name/target/new name"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("dispatch args = %q, want %q", got, want)
	}
}
