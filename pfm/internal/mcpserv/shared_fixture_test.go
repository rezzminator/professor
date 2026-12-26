package mcpserv

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// fixtureCrosschat knows two chats, alpha and beta, by their last answers.
func fixtureCrosschat(call chatrouter.FakeCall) chatrouter.FakeAnswer {
	if call.Tool == "whoami" {
		return chatrouter.FakeAnswer{Exit: 2, Text: "crosschat: whoami: the caller is not a chat", Failed: true}
	}
	for _, name := range []string{"alpha", "beta"} {
		if call.Tool == "last" && call.Args == `{"args":["`+name+`"],"json":true}` {
			return chatrouter.FakeAnswer{
				JSON: map[string]any{"address": name, "answer": name + " answer", "answered_at": 1},
			}
		}
	}
	return chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat matches it", Failed: true}
}

// newFixtureService is the package's protocol-test service over the real
// verb layer: chatrouter.Verbs on the jailed paths setupBackendPaths names, asking
// fixtureCrosschat through a crosschat MCP session of its own per call.
func newFixtureService(t testing.TB) *Service {
	t.Helper()
	resolved, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "crosschat")
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(chatrouter.EnvBin, bin)
	fake := &chatrouter.FakeCrosschat{Answer: fixtureCrosschat}
	verbs := chatrouter.NewVerbs(
		&config.Runtime{Paths: resolved},
		fake.Runner(bin, &deps.FakeRunner{}),
		paths.OSEnv{},
		io.Discard,
	)
	service, err := NewConfigured("test", io.Discard, Runtime{
		Paths:                resolved,
		Chat:                 verbs,
		AllowAmbientIdentity: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// memoryStore is the store a unit test hands its backend or Runtime: both
// databases in memory (store.OpenMemory), closed with the test.
func memoryStore(t *testing.T) *store.Store {
	t.Helper()
	database, err := store.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	return database
}
