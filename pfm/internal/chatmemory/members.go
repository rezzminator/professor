package chatmemory

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// isHerdrServer tells a Herdr server, which holds the chats of a whole session and is none of them.
func isHerdrServer(one *process) bool {
	return len(one.argv) == 2 && one.program() == "herdr" && one.argv[1] == "server"
}

// adopt gives each chat the processes whose parent is gone but whose environment names it, and finds the
// carriers: a Herdr server, and an orphan that has a chat somewhere under it.
func (table *table) adopt(chats []*chat) error {
	apart := table.apart
	carries := map[*process]bool{}
	for one, isApart := range apart {
		if !isApart {
			continue
		}
		for above := one; above != nil && !carries[above]; above = table.processes[above.parent] {
			carries[above] = above != one || isHerdrServer(one)
		}
	}
	owned := map[*process]bool{}
	for _, chat := range chats {
		for _, one := range chat.members {
			owned[one] = true
		}
	}
	var faults []error
	for _, one := range table.ordered {
		if owned[one] || apart[one] && !isHerdrServer(one) {
			continue
		}
		if isHerdrServer(one) || table.orphan(one) && carries[one] {
			table.carriers = append(table.carriers, one)
			continue
		}
		if !table.orphan(one) {
			continue
		}
		environment, err := table.environ(one)
		if err != nil {
			faults = append(faults, fmt.Errorf("whose orphan pid %d is: %w", one.pid, err))
			continue
		}
		if chat := namedChat(chats, one, environment); chat != nil {
			chat.members = append(chat.members, one.tree(func(below *process) bool { return apart[below] })...)
		}
	}
	return errors.Join(faults...)
}

// namedChat is the chat an orphan's environment names: by the process its cost ledger serves, by crosschat's chat,
// by its pane. A pane outlives a chat, so an orphan older than the chat now in it is not that chat's.
func namedChat(chats []*chat, orphan *process, environment map[string]string) *chat {
	if len(environment) == 0 {
		return nil
	}
	if served, err := strconv.Atoi(environment[claudelaunch.EnvCostLedgerPID]); err == nil {
		for _, chat := range chats {
			for _, one := range []*process{chat.host, chat.engine} {
				if one != nil && one.pid == served && orphan.start >= one.start {
					return chat
				}
			}
		}
	}
	if id := environment[paths.EnvCrosschatChat]; id != "" {
		var newest *chat
		for _, chat := range chats {
			if chat.id() == id && (newest == nil || chat.host.start > newest.host.start) {
				newest = chat
			}
		}
		if newest != nil {
			return newest
		}
	}
	pane := terminalOf(environment)
	if pane == (paths.Pane{}) {
		return nil
	}
	sharing := slices.DeleteFunc(slices.Clone(chats), func(chat *chat) bool {
		return terminalOf(chat.environ) != pane || orphan.start < chat.host.start
	})
	if len(sharing) != 1 {
		return nil
	}
	return sharing[0]
}

// terminalOf is the one terminal environment names: the Herdr pane where there is one, since a pane's own tmux
// is a program in it.
func terminalOf(environment map[string]string) paths.Pane {
	pane := paths.PaneOf(func(name string) string { return environment[name] })
	if pane.HerdrSocket != "" && pane.HerdrPane != "" {
		return paths.Pane{HerdrSocket: pane.HerdrSocket, HerdrPane: pane.HerdrPane}
	}
	if pane.TMUX != "" && pane.TMUXPane != "" {
		return paths.Pane{TMUX: pfmtmux.SocketPath(pane.TMUX), TMUXPane: pane.TMUXPane}
	}
	return paths.Pane{}
}
