package restart

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestLiveDepsReadsTheDaemonFromConfig(t *testing.T) {
	runtime := config.Runtime{Paths: paths.Values{StateDB: "/jail/state/fleet.db", Home: "/jail"}}
	plain := LiveDeps(runtime, &bytes.Buffer{}, []int{9}, chatAddress{Socket: "pfm-cc-a"})
	if plain.DaemonProbe != nil || plain.LaunchedFrom.Socket != "pfm-cc-a" ||
		!slices.Equal(plain.Spare, []int{9}) {
		t.Fatalf("plain deps = %+v", plain)
	}
	if plain.LogDir != "/jail/.local/state/pfm/log/restart" {
		t.Fatalf("log dir = %q, want the jailed home's log root", plain.LogDir)
	}
	runtime.Config.MCPServers = map[string]config.MCPServer{"chat": {Enabled: true}}
	configured := LiveDeps(runtime, &bytes.Buffer{}, nil, chatAddress{})
	if configured.DaemonProbe == nil {
		t.Fatalf("configured deps: daemon probe set %v", configured.DaemonProbe != nil)
	}
}

// TestLiveDepsReadsHerdrsRestoreSetting: the live restore decision reads the
// Herdr config the server reads, so resume_agents_on_restore turned off is
// seen as off.
func TestLiveDepsReadsHerdrsRestoreSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[session]\nresume_agents_on_restore = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_CONFIG_PATH", path)
	runtime := config.Runtime{Paths: paths.Values{StateDB: "/jail/state/fleet.db", Home: "/jail"}}
	on, err := LiveDeps(runtime, &bytes.Buffer{}, nil, chatAddress{}).ResumeOnRestore()
	if on || err != nil {
		t.Fatalf("resume_agents_on_restore = %v, %v; want false from %s", on, err, path)
	}
}

// A restart ends only chats it can answer for: not an agent it did not start,
// a chat already dead, nor one in an OpenCode window the user opened by hand.
func TestRestartChatsLeavesTheUsersOwnWindow(t *testing.T) {
	var got []string
	for _, chat := range restartChats([]compose.Row{
		{ID: "seated", Kind: compose.LiveOpenCode, Backend: "herdr", SeatID: "seat", Socket: "/s", PaneID: "w1:p1"},
		{ID: "window", Kind: compose.LiveOpenCode, Backend: "herdr", Socket: "/s", PaneID: "w1:p2"},
		{ID: "tmux", Kind: compose.LiveClaude, Socket: "cc-1", PaneID: "%1"},
		{ID: "agent", Kind: compose.Agent, Socket: "cc-2", PaneID: "%1"},
		{ID: "dead", Kind: compose.ResumeOpenCode},
	}) {
		got = append(got, chat.ID)
	}
	if want := []string{"seated", "tmux"}; !slices.Equal(got, want) {
		t.Fatalf("restarted chats = %v, want %v", got, want)
	}
}

// TestLiveFleetEndsAndReloadsThroughCrosschat: an end resolves the chat by its
// session id, or by its pane while it has none, and a reload is forced on the
// chat crosschat lists on that pane.
func TestLiveFleetEndsAndReloadsThroughCrosschat(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "crosschat")
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	pane := "tmux:" + filepath.Join(root, "cc-1") + ":%1"
	fake := &chatrouter.FakeCrosschat{Answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		switch call.Tool {
		case "resolve":
			return chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "c1", "terminal": pane}}
		case "ls":
			return chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{
				map[string]any{"chat_id": "c1", "engine": "claude", "terminal": pane},
			}}}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{}, Text: "done"}
	}}
	var asked []string
	answer := fake.Answer
	fake.Answer = func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		asked = append(asked, call.Tool+" "+strings.ReplaceAll(call.Args, root, "ROOT"))
		return answer(call)
	}
	runtime := config.Runtime{Paths: paths.Values{Home: root, TmuxDir: root}}
	fleet := liveFleet{runtime: runtime, verbs: chatrouter.Verbs{
		Verbs:  pfmchat.Verbs{Runtime: &runtime, Warnings: io.Discard},
		Env:    &paths.MapEnv{Values: map[string]string{chatrouter.EnvBin: bin}},
		Runner: fake.Runner(bin, &deps.FakeRunner{}),
		Panes: func(_ context.Context, socket string) (map[string]chatrouter.PaneFacts, error) {
			if socket != filepath.Join(root, "cc-1") {
				return nil, errors.New("no server at " + socket)
			}
			return map[string]chatrouter.PaneFacts{"%1": {PID: 7}}, nil
		},
		Session: func(context.Context, string) (string, error) { return "", nil },
	}}
	chat := headless.Chat{ID: "sess-a", Socket: "cc-1", Pane: "%1"}
	unnamed := chat
	unnamed.ID = ""
	ctx := context.Background()
	if err := errors.Join(fleet.End(ctx, chat), fleet.End(ctx, unnamed), fleet.Reload(ctx, chat)); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`resolve {"args":["sess-a"]}`, `end {"args":["c1"]}`,
		`resolve {"args":["tmux:ROOT/cc-1:%1"]}`, `end {"args":["c1"]}`,
		`ls {"json":true}`, `reload {"chat":"c1","force":true}`,
	}
	if !slices.Equal(asked, want) {
		t.Fatalf("crosschat was asked %q\nwant %q", asked, want)
	}
	if pid, err := fleet.PanePID(ctx, chat); pid != 7 || err != nil {
		t.Fatalf("pane pid = %d, %v; want 7", pid, err)
	}
	gone := chat
	gone.Pane = "%9"
	if pid, err := fleet.PanePID(ctx, gone); err == nil || err.Error() != "pane %9 is gone" {
		t.Fatalf("pane pid of a gone pane = %d, %v; want \"pane %%9 is gone\"", pid, err)
	}
}
