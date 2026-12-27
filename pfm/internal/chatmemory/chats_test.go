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
