package chatmemory

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/gather"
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

// foreign reports a process under another chat's host or a carrier, wherever it runs.
func (table *table) foreign(one *process, chat *chat) bool {
	for above := one; above != nil && above != chat.host; above = table.processes[above.parent] {
		if table.apart[above] || slices.Contains(table.carriers, above) {
			return true
		}
	}
	return false
}

// owned reports whether one is install's; known is false for a process that ended or that the kernel withholds.
func (table *table) owned(install gather.Install, one *process) (mine, known bool, err error) {
	if one.mine != nil {
		return *one.mine, true, nil
	}
	if environment, err := table.environ(one); environment == nil {
		return false, false, err
	}
	mine, err = install.Owns(table.procs, gather.Identity{PID: one.pid})
	if gather.IsGone(err) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if same, err := table.still(one); !same || err != nil {
		return false, false, err
	}
	one.mine = &mine
	return mine, true, nil
}

// ownPrograms tells the pfm of the install at home and the crosschat it uses by the program file a process runs,
// which no job can claim by its command line.
func ownPrograms(home string, env paths.Env) func(executable string) bool {
	pfm := gather.InstallAt(home).Binary
	crosschat := paths.CrosschatBinary(env, home)
	return func(executable string) bool {
		switch filepath.Base(executable) {
		case filepath.Base(pfm):
			return paths.PhysicalPath(executable) == paths.PhysicalPath(pfm)
		case filepath.Base(crosschat): // each version runs from a directory of its own beside the stable link
			versions := paths.PhysicalPath(filepath.Dir(crosschat))
			return strings.HasPrefix(paths.PhysicalPath(executable), versions+string(filepath.Separator))
		}
		return false
	}
}
