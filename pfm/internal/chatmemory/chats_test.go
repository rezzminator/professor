package chatmemory

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Where a chat's engine is, what the kernel must spare for it, and which words name it.
func TestChatsFindTheEngine(t *testing.T) {
	mark := []string{ourMark()}
	named := []string{ourMark(), "CROSSCHAT_CHAT=x"}
	herdr := running{pid: 9, parent: 1, argv: "herdr server"}
	unmarked := []string{"HOME=" + seatHome, "CROSSCHAT_CHAT=x"}
	for _, tc := range []struct {
		name      string
		processes []running
		want      string // host, engine, spared, label
	}{
		{"wrapped", []running{
			{pid: 10, parent: 1, argv: "pfm --config c internal seat-host s", env: named},
			{pid: 11, parent: 10, argv: "sh -c codex", env: mark},
			{pid: 12, parent: 11, argv: "/opt/codex-own", env: mark},
			{pid: 13, parent: 12, argv: "claude -p", env: mark},
		}, "10 12 [10 11 12] x"},
		{"no engine", []running{
			{pid: 10, parent: 1, argv: "pfm internal seat-host s", env: mark},
			{pid: 11, parent: 10, argv: "zsh"},
			{pid: 12, parent: 11, argv: "vim"},
		}, "10 0 [10 11] s"},
		{"tmux names its starter", []running{
			{pid: 10, parent: 1, argv: "tmux -L ox-1-2-3 new", name: "tmux: server", env: named},
			{pid: 11, parent: 10, argv: "zsh", env: mark},
		}, "10 0 [10 11] of pid 10"},
		{"launched before marks", []running{
			{pid: 10, parent: 1, argv: "pfm internal seat-host s", exe: seatHome + "/.local/bin/pfm"},
		}, "10 0 [10] s"},
		{"an engine talking to a person", []running{
			{pid: 9, parent: 1, argv: "crosschat start"},
			{pid: 10, parent: 9, argv: "claude --resume", env: named},
		}, ""},
		{"codex behind two scripts", []running{
			{pid: 9, parent: 1, argv: "crosschat start"},
			{pid: 10, parent: 9, argv: "sh run", env: named},
			{pid: 11, parent: 10, argv: "node codex", env: named},
			{pid: 12, parent: 11, argv: "codex exec hi", env: named},
		}, "10 12 [10 11 12] x"},
		{"another install's", []running{
			{pid: 10, parent: 1, argv: "pfm internal seat-host s", env: []string{paths.EnvInstallMark + "=other"}},
		}, ""},
		{"right under Herdr, without a mark", []running{
			herdr,
			{pid: 10, parent: 9, argv: "claude --session-id 1 -- exec -p", env: unmarked},
			{pid: 11, parent: 10, argv: "codex", env: unmarked},
		}, "10 10 [10] x"},
		{"behind a pane's shell", []running{
			herdr,
			{pid: 10, parent: 9, argv: "zsh", env: mark},
			{pid: 11, parent: 10, argv: "/opt/codex-own -p exec resume", env: mark},
			{pid: 12, parent: 9, argv: "zsh", env: mark},
			{pid: 13, parent: 12, argv: "opencode --agent run /src", env: mark},
		}, "11 11 [11] of pid 11|13 13 [13] of pid 13"},
		{"no chats in panes", []running{
			herdr,
			{pid: 10, parent: 9, argv: "claude --model m -p hi", env: mark},
			{pid: 11, parent: 10, argv: "claude", env: mark},
			{pid: 12, parent: 9, argv: "codex -m resume exec hi", env: mark},
			{pid: 13, parent: 9, argv: "opencode --log-level INFO run hi", env: mark},
			{pid: 14, parent: 9, argv: "claude mcp list", env: mark},
			{pid: 15, parent: 9, argv: "codex app-server", env: mark},
			{pid: 16, parent: 9, argv: "opencode serve", env: mark},
			{pid: 17, parent: 9, argv: "vim claude", env: mark},
			{pid: 20, parent: 9, argv: "claude", env: mark},
		}, "20 20 [20] of pid 20"},
		{"whose engine a pane holds", []running{
			herdr,
			{pid: 10, parent: 9, argv: "claude", env: []string{paths.EnvInstallMark + "=other", "HOME=" + seatHome}},
			{pid: 11, parent: 9, argv: "claude", env: []string{"HOME=/elsewhere"}},
			{pid: 12, parent: 9, argv: "claude", env: []string{"TERM=xterm"}},
			{pid: 13, parent: 9, argv: "claude", env: []string{ourMark(), "HOME=/elsewhere"}},
		}, "13 13 [13] of pid 13"},
		{"a pane's chat with a host of its own", []running{
			herdr,
			{pid: 10, parent: 9, argv: "pfm internal seat-host s", env: mark},
			{pid: 11, parent: 10, argv: "claude", env: mark},
			{pid: 12, parent: 9, argv: "zsh", env: mark},
			{pid: 13, parent: 12, argv: "crosschat call", env: mark},
			{pid: 14, parent: 13, argv: "claude -p hi", env: named},
		}, "10 11 [10 11] s|14 14 [14] x"},
		{"a Codex screen beside its app server", []running{
			herdr,
			{pid: 10, parent: 9, argv: "crosschat codex-screen -- codex", env: unmarked},
			{pid: 11, parent: 10, argv: "codex app-server", env: unmarked},
			{pid: 12, parent: 10, argv: "codex --remote unix:///x", env: unmarked},
		}, "10 11 [10 11] x"},
		{"a terminal outside Herdr", []running{
			{pid: 10, parent: 1, argv: "zsh", env: mark},
			{pid: 11, parent: 10, argv: "claude", env: mark},
		}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newHost(t, 1, tc.processes...)
			host.keeper.Runtime.Config.Codex.Binary = "/opt/codex-own"
			table, err := readTable(host.groups, testUID)
			if err != nil {
				t.Fatal(err)
			}
			chats, err := table.chats(host.keeper.Runtime)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, chat := range chats {
				engine, spared := 0, []int{}
				if chat.engine != nil {
					engine = chat.engine.pid
				}
				for one, isSpared := range chat.spared {
					if isSpared {
						spared = append(spared, one.pid)
					}
				}
				slices.Sort(spared)
				got = append(got, fmt.Sprintf("%d %d %v %s", chat.host.pid, engine, spared, chat.label()))
			}
			if joined := strings.Join(got, "|"); joined != tc.want {
				t.Fatalf("chats = %q, want %q", joined, tc.want)
			}
		})
	}
}
