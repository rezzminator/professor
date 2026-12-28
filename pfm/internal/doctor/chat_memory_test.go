package doctor

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatmemory"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// Every state of the limit has its own row; only a limit in force on every chat is an OK one.
func TestChatMemoryRows(t *testing.T) {
	const (
		row     = "doctor: chat_memory limit=24GB "
		healthy = "LoadState=loaded\nUnitFileState=enabled\nActiveState=active\n"
		repair  = " — run: systemctl --user restart pfm-chat-memory.service, then read: " +
			"journalctl --user -u pfm-chat-memory.service -n 20\n"
		start = " — start with: systemctl --user enable --now pfm-chat-memory.service\n"
		unit  = "doctor: service-manager=systemd unit=pfm-chat-memory.service "
		held  = row + "chats=2 all held\n"
	)
	good := []chatmemory.Coverage{{Host: 10, Chat: "a"}, {Host: 20, Chat: "b"}}
	for _, tc := range []struct {
		name     string
		limit    int
		launchd  bool
		noTool   bool
		unit     string
		linger   deps.RunResult
		chats    []chatmemory.Coverage
		coverErr error
		listErr  error
		warnings int
		want     string
	}{
		{name: "unset", want: "doctor: chat_memory limit=off (chat.memoryLimitGB is not set)\n"},
		{name: "in force", limit: 24, unit: healthy, chats: good, want: held},
		{name: "no chats", limit: 24, unit: healthy, want: row + "chats=0 all held\n"},
		{
			name: "macOS", limit: 24, launchd: true, warnings: 1,
			want: row + "not in force — a chat's memory can be limited only under systemd on Linux; set chat.memoryLimitGB to null\n",
		},
		{
			name: "no systemd", limit: 24, noTool: true, warnings: 1,
			want: row + "not in force — no systemd user manager on this host; set chat.memoryLimitGB to null\n",
		},
		{
			name: "not installed", limit: 24, unit: "LoadState=not-found\nUnitFileState=\nActiveState=inactive\n", chats: good, warnings: 1,
			want: unit + "present=false enabled=false active=inactive — run pfm install --yes\n",
		},
		{
			name: "not enabled", limit: 24, unit: "LoadState=loaded\nUnitFileState=disabled\nActiveState=active\n", chats: good, warnings: 1,
			want: unit + "present=true enabled=false active=active" + start,
		},
		{
			name: "not running", limit: 24, unit: "LoadState=loaded\nUnitFileState=enabled\nActiveState=failed\n", chats: good, warnings: 1,
			want: unit + "present=true enabled=true active=failed" + start,
		},
		{
			name: "manager answers nothing", limit: 24, unit: "", chats: good, warnings: 1,
			want: unit + "could_not_ask error=systemctl --user show --property=LoadState,UnitFileState,ActiveState " +
				"pfm-chat-memory.service answered without LoadState: \"\"\n",
		},
		{
			name: "linger off", limit: 24, unit: healthy, linger: deps.RunResult{Stdout: []byte("no\n")}, chats: good, warnings: 1,
			want: row + "linger is off: the user manager ends at your last logout and takes every chat with it — run: loginctl enable-linger\n",
		},
		{
			name: "linger unread", limit: 24, unit: healthy, linger: deps.RunResult{ExitCode: 1, Stderr: []byte("no bus")}, chats: good, warnings: 1,
			want: row + "could_not_ask whether the user manager outlives a logout: loginctl show-user 1000 --property=Linger --value: " +
				"loginctl exited 1: no bus\n",
		},
		{
			name: "chats unread", limit: 24, unit: healthy, coverErr: errors.Join(errors.New("one"), errors.New("two")), warnings: 1,
			want: row + "could_not_ask which chats it holds: one two\n",
		},
		{
			name: "chats outside", limit: 24, unit: healthy, warnings: 3,
			chats: append([]chatmemory.Coverage{
				{Host: 30, Chat: "c", Gap: "it runs outside"}, {Host: 40, Chat: "d", Gap: "it has no limit"}, {Host: 50, Gap: "it swaps"},
			}, good...),
			want: row + "does not hold the chat \"Third\": it runs outside" + repair +
				row + "does not hold the chat d (seat-host pid 40): it has no limit" + repair +
				row + "does not hold the chat of seat-host pid 50: it swaps" + repair,
		},
		{
			name: "names unread", limit: 24, unit: healthy, listErr: errors.New("crosschat is down"), warnings: 2,
			chats: []chatmemory.Coverage{{Host: 30, Chat: "c", Gap: "it runs outside"}},
			want: row + "could_not_ask the chats' names: crosschat is down\n" +
				row + "does not hold the chat c (seat-host pid 30): it runs outside" + repair,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			if !tc.noTool {
				runner.ScriptLookPath("systemctl", "/usr/bin/systemctl", nil)
			}
			runner.Script([]string{"systemctl", "--user", "show"}, deps.RunResult{Stdout: []byte(tc.unit)}, nil)
			if tc.linger.Stdout == nil && tc.linger.ExitCode == 0 {
				tc.linger.Stdout = []byte("yes\n")
			}
			runner.Script([]string{"loginctl"}, tc.linger, nil)
			kind := servicemanager.KindSystemd
			if tc.launchd {
				kind = servicemanager.KindLaunchd
			}
			probe := chatMemoryProbe{
				kind: kind, manager: serviceManagerFor(servicemanager.KindSystemd), runner: runner, uid: 1000,
				cover: func() ([]chatmemory.Coverage, error) { return tc.chats, tc.coverErr },
				listed: func(context.Context) ([]chatrouter.Listed, error) {
					return []chatrouter.Listed{{ChatID: "c", Name: "Third"}, {ChatID: "e", Name: "Other"}}, tc.listErr
				},
			}
			if tc.listErr != nil {
				probe.listed = func(context.Context) ([]chatrouter.Listed, error) { return nil, tc.listErr }
			}
			var output strings.Builder
			if warnings := probe.print(
				context.Background(),
				&output,
				tc.limit,
			); warnings != tc.warnings ||
				output.String() != tc.want {
				t.Fatalf("%d warnings, want %d\n%s\nwant\n%s", warnings, tc.warnings, output.String(), tc.want)
			}
		})
	}
}
