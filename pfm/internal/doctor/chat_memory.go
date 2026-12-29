package doctor

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/chatmemory"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/pyvalue"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

const chatMemoryUnit = "pfm-chat-memory.service"

// chatMemoryProbe is what the chat_memory rows ask the host.
type chatMemoryProbe struct {
	kind    servicemanager.Kind
	manager serviceManagerProbe
	runner  deps.Runner
	uid     int
	cover   func() ([]chatmemory.Coverage, error)
	listed  func(context.Context) ([]chatrouter.Listed, error)
}

func hostChatMemoryProbe(stderr io.Writer, dependencies Dependencies, runtime config.Runtime) chatMemoryProbe {
	uid := servicemanager.UID()
	return chatMemoryProbe{
		kind: servicemanager.Native(), manager: hostServiceManager, runner: dependencies.Runner, uid: uid,
		cover: func() ([]chatmemory.Coverage, error) {
			return chatmemory.ChatsHeld(runtime, gather.Cgroups{}, dependencies.Env, clock.Real, uid)
		},
		listed: func(ctx context.Context) ([]chatrouter.Listed, error) {
			verbs := chatrouter.NewVerbs(&runtime, dependencies.Runner, dependencies.Env, stderr)
			chats, err := verbs.Chats(ctx, chatrouter.ChatsRequest{})
			return chats.Rows, err
		},
	}
}

// print writes whether chat.memoryLimitGB is in force on every live chat, one row when it is, and returns
// the warnings: each thing missing, with its fix, and each question that got no answer.
func (probe chatMemoryProbe) print(ctx context.Context, stdout io.Writer, limitGB int) (warnings int) {
	if limitGB == 0 {
		fmt.Fprintf(stdout, "doctor: chat_memory limit=off (%s is not set)\n", config.KeyChatMemoryLimitGB)
		return 0
	}
	warn := func(format string, values ...any) {
		warnings += printRow(
			stdout,
			"doctor: chat_memory limit=%dGB "+format+"\n",
			append([]any{limitGB}, values...)...)
	}
	if probe.kind != servicemanager.KindSystemd {
		warn("not in force — a chat's memory can be limited only under systemd on Linux; set %s to null",
			config.KeyChatMemoryLimitGB)
		return warnings
	}
	report := probe.manager.report(ctx, probe.runner, chatMemoryUnit)
	if !report.Present {
		warn("not in force — no systemd user manager on this host; set %s to null", config.KeyChatMemoryLimitGB)
		return warnings
	}
	if unit := report.Unit; unit.Err != nil || !unit.Present || !unit.Enabled || !unit.Active {
		warnings += printServiceUnit(stdout, report, "")
	}
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(deps.ProbeTimeout))
	defer cancel()
	switch lingers, err := servicemanager.Lingers(bounded, probe.runner, probe.uid); {
	case err != nil:
		warn("could_not_ask whether the user manager outlives a logout: %v", err)
	case !lingers:
		warn("linger is off: the user manager ends at your last logout and takes every chat with it — " +
			"run: loginctl enable-linger")
	}
	chats, err := probe.cover()
	if err != nil {
		warn("could_not_ask which chats it holds: %s", pyvalue.OneLine(err.Error()))
		return warnings
	}
	var names []chatrouter.Listed
	for _, chat := range chats {
		if chat.Gap == "" {
			continue
		}
		if names == nil {
			if names, err = probe.listed(ctx); err != nil {
				warn("could_not_ask the chats' names: %s", pyvalue.OneLine(err.Error()))
			}
		}
		warn("does not hold %s: %s — run: systemctl --user restart %s, then read: journalctl --user -u %s -n 20",
			installer.EscapeControl(chatMemoryName(chat, names)), chat.Gap, chatMemoryUnit, chatMemoryUnit)
	}
	if warnings == 0 {
		fmt.Fprintf(stdout, "doctor: chat_memory limit=%dGB chats=%d all held\n", limitGB, len(chats))
	}
	return warnings
}

// chatMemoryName is a chat as the user sees it, else by what its seat-host is.
func chatMemoryName(chat chatmemory.Coverage, names []chatrouter.Listed) string {
	for index := range names {
		one := &names[index]
		if one.Name != "" && chat.Chat != "" && (one.ChatID == chat.Chat || one.SessionID == chat.Chat) {
			return fmt.Sprintf("the chat %q", one.Name)
		}
	}
	if chat.Chat != "" {
		return fmt.Sprintf("the chat %s (seat-host pid %d)", chat.Chat, chat.Host)
	}
	return fmt.Sprintf("the chat of seat-host pid %d", chat.Host)
}
