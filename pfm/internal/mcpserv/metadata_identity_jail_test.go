//go:build jail

package mcpserv

import (
	"context"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// metadataIdentityService installs two deterministic live Codex rows through
// the same list callback production uses. The rows are the authority for the
// thread-id -> tmux-seat binding; no caller environment is populated, so the
// test catches servers that accidentally read their own process instead of
// the requesting MCP session.
func metadataIdentityService(t *testing.T) *Service {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	jail := newStdioJail(t)
	t.Setenv("HOME", jail.home)
	t.Setenv("TMUX", "")
	t.Setenv("CHAT_CALL_SOCKET", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("TMUX_TMPDIR", jail.tmuxBase)
	t.Setenv(resolve.ClaudeSessionEnv, "")
	t.Setenv(resolve.CodexThreadEnv, "")
	t.Setenv(pfmcall.SenderSessionEnv, "")
	t.Setenv(pfmcall.SenderLabelEnv, "")
	t.Setenv(pfmcall.SenderIDEnv, "")
	t.Setenv(paths.EnvHome, jail.home)
	t.Setenv(paths.EnvCacheDB, jail.database)
	t.Setenv(paths.EnvSIDDir, jail.sid)
	t.Setenv(paths.EnvClaudeRoots, jail.claude)
	t.Setenv(paths.EnvCodexHome, jail.codex)
	t.Setenv(paths.EnvTmuxDir, jail.tmuxDir)
	t.Setenv(paths.EnvProcRoot, jail.proc)
	resolved, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	rows := []compose.Row{
		{
			SessionName: jail.session, ID: "thread-a", CWD: "/work/alpha", Project: "alpha",
			Name: "Codex A", Kind: compose.LiveCodex, Socket: jail.socket, PaneID: jail.pane,
		},
		{
			SessionName: jail.busySession, ID: "thread-b", CWD: "/work/beta", Project: "beta",
			Name: "Codex B", Kind: compose.LiveCodex, Socket: jail.busySocket, PaneID: "%0",
		},
	}
	service, err := NewConfigured("test", io.Discard, Runtime{
		Store: memoryStore(t),
		Paths: resolved,
		Chat:  &fakeChatVerbs{listed: chat.ListResult{Rows: rows, Matched: len(rows)}, resolves: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close() })
	return service
}

// TestMetadataIdentityNormalizesSelfBeforeTheChatVerbs pins that "self" on
// last and status is the REQUEST's caller — resolved from the call's
// metadata before the verb runs, while the literal self target remains intact.
func TestMetadataIdentityNormalizesSelfBeforeTheChatVerbs(t *testing.T) {
	service := metadataIdentityService(t)
	// The service's verb fake already lists the jailed Codex seats the caller
	// resolves against; the verbs under test answer beside them.
	verbs := service.backend.chat.(*fakeChatVerbs)
	verbs.resolveScopedSelf = true
	verbs.last = chat.LastResult{Text: "self answer\n"}
	verbs.status = headless.Status{
		Name: "Codex A", State: headless.StateIdle, Engine: pfmengine.Codex, SessionID: "thread-a",
	}
	protocol := connectInMemory(t, service.Server())
	meta := mcp.Meta{"threadId": "thread-a"}
	last := callToolWithMeta[LastOutput](t, protocol.clientSession, "last", meta, LastInput{Target: "self"})
	if last.Target != "self" || last.Text != "self answer" {
		t.Fatalf("last(self) = %+v", last)
	}
	status := callToolWithMeta[StatusOutput](
		t,
		protocol.clientSession,
		"status",
		meta,
		StatusInput{Target: "self"},
	)
	if status.Name != "Codex A" || status.SessionID != "thread-a" {
		t.Fatalf("status(self) = %+v", status)
	}
	if want := []chat.LastRequest{{Target: "self"}}; !reflect.DeepEqual(verbs.lasts, want) {
		t.Fatalf("self Last calls = %+v, want %+v", verbs.lasts, want)
	}
	if want := []chat.StatusRequest{{Target: "self"}}; !reflect.DeepEqual(verbs.statuses, want) {
		t.Fatalf("self Status calls = %+v, want %+v", verbs.statuses, want)
	}
	if !reflect.DeepEqual(verbs.resolvedSelfIDs, []string{"thread-a"}) ||
		!reflect.DeepEqual(verbs.resolvedStatusIDs, []string{"thread-a"}) {
		t.Fatalf("scoped identities: last=%v status=%v, want thread-a", verbs.resolvedSelfIDs, verbs.resolvedStatusIDs)
	}
}

func TestChatNewDefaultsToRequestScopedCallerCWD(t *testing.T) {
	service := metadataIdentityService(t)
	var calls [][]string
	service.backend.dispatch = func(_ context.Context, args []string, stdout, _ io.Writer) int {
		calls = append(calls, append([]string(nil), args...))
		_, _ = io.WriteString(stdout, "launched\n")
		return 0
	}
	protocol := connectInMemory(t, service.Server())
	created := callToolWithMeta[ActionOutput](
		t, protocol.clientSession, "new", mcp.Meta{"threadId": "thread-a"},
		NewInput{Name: "child"},
	)
	if created.Status != "ok" || created.Code != 0 {
		t.Fatalf("request-scoped new = %+v", created)
	}
	want := [][]string{{"chat", "new", "--name", "child", "--engine", "cx", "--cwd", "/work/alpha"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("new dispatch calls = %q, want %q", calls, want)
	}
}

// TestMCPMetadataThreadIdentityRoutesDistinctCodexSeats pins the real
// protocol boundary for a long-lived MCP server: each call's _meta.threadId
// selects its own live row for whoami, self capture, and self call. The
// calls are repeated concurrently so a cached sender or cached caller
// identity cannot leak seat A into seat B.
func TestMCPMetadataThreadIdentityRoutesDistinctCodexSeats(t *testing.T) {
	testjail.TmuxServer(t)
	service := metadataIdentityService(t)
	verbs := service.backend.chat.(*fakeChatVerbs)
	clients := []protocolClient{
		connectInMemory(t, service.Server()),
		connectInMemory(t, service.Server()),
	}
	metas := []mcp.Meta{
		{"threadId": "thread-a"},
		{"threadId": "thread-b"},
	}
	wantSessions := []string{"fixture-session", "busy-session"}

	for index := range clients {
		whoami := callToolWithMeta[WhoamiOutput](
			t, clients[index].clientSession, "whoami", metas[index], WhoamiInput{},
		)
		if whoami.Status != "ok" || whoami.ID != metas[index]["threadId"] ||
			whoami.Session != wantSessions[index] || whoami.Engine != string(pfmengine.Codex) {
			t.Errorf(
				"whoami[%d] = %+v, want thread %q on %s",
				index,
				whoami,
				metas[index]["threadId"],
				wantSessions[index],
			)
		}

		thread := metas[index]["threadId"].(string)
		verbs.reached, verbs.calls = nil, nil
		assertReaches(t, clients[index], metas[index], "self", verbs, thread)
		want := []fakeCall{{"self", chat.CallSender{Session: thread}}}
		if !reflect.DeepEqual(verbs.calls, want) {
			t.Errorf("call[%d] was sent as %+v, want %+v", index, verbs.calls, want)
		}
	}

	var wait sync.WaitGroup
	errs := make(chan string, len(clients))
	for index := range clients {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			for iteration := 0; iteration < 10; iteration++ {
				whoami := callToolWithMeta[WhoamiOutput](
					t, clients[index].clientSession, "whoami", metas[index], WhoamiInput{},
				)
				if whoami.ID != metas[index]["threadId"] || whoami.Session != wantSessions[index] {
					errs <- "cross-talk"
					return
				}
			}
		}()
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	// A metadata-free call after valid calls must not inherit either caller.
	missing := callToolWithMeta[WhoamiOutput](
		t, clients[0].clientSession, "whoami", nil, WhoamiInput{},
	)
	if missing.Status != "not_found" || missing.Session != "" || missing.ID != "" {
		t.Fatalf("metadata-free whoami inherited a prior callEngine: %+v", missing)
	}
}

func TestMCPRawPaneUsesRequestCallerSocketAcrossTools(t *testing.T) {
	testjail.TmuxServer(t)
	service := metadataIdentityService(t)
	client := connectInMemory(t, service.Server())
	meta := mcp.Meta{"threadId": "thread-a"}
	want := callToolWithMeta[WhoamiOutput](
		t, client.clientSession, "whoami", meta, WhoamiInput{},
	)
	if want.SocketPath == "" || want.Pane == "" {
		t.Fatalf("request caller identity lacks a raw tmux destination: %+v", want)
	}

	pane := filepath.Base(want.SocketPath) + ":" + want.Pane
	verbs := service.backend.chat.(*fakeChatVerbs)
	verbs.targets = nil
	assertReaches(t, client, meta, want.Pane, verbs, pane)
	// crosschat is this server's child: capture and keys name the pane by the caller's own tmux server.
	terminal := "tmux:" + want.SocketPath + ":" + want.Pane
	if len(verbs.targets) != 3 || verbs.targets[0] != terminal || verbs.targets[1] != terminal {
		t.Errorf("capture and keys were handed %q; want %q", verbs.targets, terminal)
	}
}

// assertReaches captures, presses a key in and calls target as meta's caller, and wants every one of them
// to have reached the chat of session.
func assertReaches(
	t *testing.T, client protocolClient, meta mcp.Meta, target string, verbs *fakeChatVerbs, session string,
) {
	t.Helper()
	captured := callToolWithMeta[CaptureOutput](
		t, client.clientSession, "capture", meta, CaptureInput{Target: target},
	)
	keyed := callToolWithMeta[KeysOutput](
		t, client.clientSession, "keys", meta, KeysInput{Target: target, Keys: []string{"Escape"}},
	)
	called := callToolWithMeta[CallOutput](
		t, client.clientSession, "call", meta, CallInput{Target: target, Message: "hi"},
	)
	if captured.Code != 0 || keyed.Code != 0 || called.Code != 0 ||
		!reflect.DeepEqual(verbs.reached, []string{session, session, session}) {
		t.Errorf("capture, keys, call of %q = %+v, %+v, %+v, reached %q; want three times %q",
			target, captured, keyed, called, verbs.reached, session)
	}
}

func TestMCPResolveBindsRelativeTargetsToEachRequestCaller(t *testing.T) {
	service := metadataIdentityService(t)
	clients := []protocolClient{
		connectInMemory(t, service.Server()),
		connectInMemory(t, service.Server()),
	}
	metas := []mcp.Meta{{"threadId": "thread-a"}, {"threadId": "thread-b"}}

	verbs := service.backend.chat.(*fakeChatVerbs)
	for index, name := range []string{"self", "me"} {
		for _, kind := range []resolve.Kind{resolve.Label, resolve.Session, resolve.CxWindow} {
			verbs.seatsAsked = nil
			callToolWithMeta[ResolveOutput](
				t, clients[index].clientSession, "resolve", metas[index],
				ResolveInput{Kind: string(kind), Name: name},
			)
			// The verb gets the word with the requesting chat bound to it, never the server's own.
			want := []string{name + "/@" + []string{"thread-a", "thread-b"}[index]}
			if !slices.Equal(verbs.seatsAsked, want) {
				t.Fatalf("resolve(%s, %s) asked %q, want %q", kind, name, verbs.seatsAsked, want)
			}
		}
	}

	caller := callToolWithMeta[WhoamiOutput](
		t, clients[0].clientSession, "whoami", metas[0], WhoamiInput{},
	)
	t.Setenv("CHAT_CALL_SOCKET", filepath.Join(service.backend.paths.TmuxDir, "cx-ambient-other"))
	for _, kind := range []resolve.Kind{resolve.Label, resolve.Session, resolve.CxWindow} {
		raw := callToolWithMeta[ResolveOutput](
			t, clients[0].clientSession, "resolve", metas[0],
			ResolveInput{Kind: string(kind), Name: " %2 "},
		)
		if raw.Status != "ok" || raw.Code != 0 ||
			raw.SocketPath != caller.SocketPath || raw.Pane != "%2" {
			t.Fatalf("resolve(%s, %%2) = %+v, want caller socket %q", kind, raw, caller.SocketPath)
		}
	}
}

func TestMCPResolveRefusesRelativeTargetsWithoutAValidCaller(t *testing.T) {
	service := metadataIdentityService(t)
	client := connectInMemory(t, service.Server())
	t.Setenv("CHAT_CALL_SOCKET", filepath.Join(service.backend.paths.TmuxDir, "cx-ambient-other"))
	badMetas := []mcp.Meta{nil, {"threadId": "not-a-live-thread"}}
	for _, meta := range badMetas {
		for _, kind := range []resolve.Kind{resolve.Label, resolve.Session, resolve.CxWindow} {
			for _, name := range []string{"self", "me", "%2", ` "self" `, ` "%2" `} {
				resolved := callToolWithMeta[ResolveOutput](
					t, client.clientSession, "resolve", meta,
					ResolveInput{Kind: string(kind), Name: name},
				)
				if resolved.Status != statusNotFound || resolved.Code != 1 ||
					resolved.SocketPath != "" || resolved.Pane != "" {
					t.Fatalf("resolve(%s, %q, meta=%v) = %+v, want refusal", kind, name, meta, resolved)
				}
			}
		}

		verbs := service.backend.chat.(*fakeChatVerbs)
		verbs.seat = chatrouter.Seat{Target: chat.CallTarget{SocketPath: "/t/cc-1700000002-1-3", Pane: "%0"}}
		explicit := callToolWithMeta[ResolveOutput](
			t, client.clientSession, "resolve", meta,
			ResolveInput{Kind: string(resolve.Label), Name: "Codex B"},
		)
		if explicit.Status != "ok" || explicit.Code != 0 || explicit.Pane != "%0" ||
			!strings.HasSuffix(explicit.SocketPath, "cc-1700000002-1-3") {
			t.Fatalf("explicit resolve(meta=%v) = %+v", meta, explicit)
		}
	}
}

// A shared HTTP daemon can be launched by a developer from inside Claude. A
// metadata-free request belongs to no chat and must not inherit that launcher's
// session id, even when the daemon process has a real ambient Claude identity.
func TestMetadataFreeDaemonIdentityDoesNotInheritAmbientClaude(t *testing.T) {
	service := metadataIdentityService(t)
	client := connectInMemory(t, service.Server())
	t.Setenv(resolve.ClaudeSessionEnv, "ambient-launcher-session")

	whoami := callToolWithMeta[WhoamiOutput](
		t, client.clientSession, "whoami", nil, WhoamiInput{},
	)
	if whoami.Status != "not_found" || whoami.Session != "" ||
		whoami.ID != "" || whoami.Engine != "" || whoami.Source != "" {
		t.Fatalf("metadata-free daemon request inherited ambient Claude identity: %+v", whoami)
	}
}

// TestMCPMetadataIdentityRefusesMissingUnknownAndMalformedValues pins the
// fail-closed edge: no metadata, an unknown thread, and a non-string value
// cannot impersonate a live row or make self resolve to an arbitrary pane.
func TestMCPMetadataIdentityRefusesMissingUnknownAndMalformedValues(t *testing.T) {
	service := metadataIdentityService(t)
	client := connectInMemory(t, service.Server())
	tests := []struct {
		name   string
		meta   mcp.Meta
		status string
	}{
		{name: "missing", meta: nil, status: statusNotFound},
		{name: "unknown", meta: mcp.Meta{"threadId": "not-a-live-thread"}, status: statusNotFound},
		{name: "non-string", meta: mcp.Meta{"threadId": 7}, status: statusError},
		{name: "empty", meta: mcp.Meta{"threadId": ""}, status: statusError},
		{name: "outer whitespace", meta: mcp.Meta{"threadId": " thread-a "}, status: statusError},
		{name: "control character", meta: mcp.Meta{"threadId": "thread-a\n"}, status: statusError},
		{name: "wrong key spelling", meta: mcp.Meta{"thread_id": "thread-a"}, status: statusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			whoami := callToolWithMeta[WhoamiOutput](
				t, client.clientSession, "whoami", test.meta, WhoamiInput{},
			)
			if whoami.Status != test.status || whoami.Session != "" {
				t.Fatalf("whoami = %+v, want %s", whoami, test.status)
			}
			captured := callToolWithMeta[CaptureOutput](
				t, client.clientSession, "capture", test.meta, CaptureInput{Target: "self"},
			)
			if captured.Status != test.status || captured.Code == 0 || captured.Text != "" {
				t.Fatalf("capture = %+v, want %s", captured, test.status)
			}
			called := callToolWithMeta[CallOutput](
				t, client.clientSession, "call", test.meta, CallInput{
					Target: "self", Message: "must not impersonate",
				},
			)
			if called.Code == 0 || called.Unsigned {
				t.Fatalf("call = %+v, want refusal without a signed/typed impersonation", called)
			}
		})
	}
}

func TestMCPMetadataSignsExplicitTargetWithoutRedirectingIt(t *testing.T) {
	testjail.TmuxServer(t)
	service := metadataIdentityService(t)
	verbs := service.backend.chat.(*fakeChatVerbs)
	client := connectInMemory(t, service.Server())
	output := callToolWithMeta[CallOutput](
		t, client.clientSession, "call", mcp.Meta{"threadId": "thread-a"},
		CallInput{Target: "busy-session", Message: "explicit target provenance"},
	)
	want := []fakeCall{{"busy-session", chat.CallSender{Session: "thread-a"}}}
	if output.Code != 0 || !reflect.DeepEqual(verbs.calls, want) {
		t.Fatalf("explicit target call = %+v, sent as %+v; want %+v", output, verbs.calls, want)
	}
}
