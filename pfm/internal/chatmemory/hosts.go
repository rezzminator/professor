package chatmemory

import (
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// engineMatcher tells whose command line one is by the programs machine starts, "" for no engine's.
func engineMatcher(machine config.Config) func(argv []string) pfmengine.ID {
	claude, codex := []string{machine.Claude.Binary}, []string{machine.Codex.Binary}
	for _, account := range machine.Accounts {
		claude = append(claude, machine.EffectiveClaude(account.ID).Binary)
	}
	for _, account := range machine.CodexAccounts {
		codex = append(codex, machine.EffectiveCodex(account.ID).Binary)
	}
	return func(argv []string) pfmengine.ID {
		switch {
		case gather.IsClaudeCommand(argv, claude...):
			return pfmengine.Claude
		case gather.IsCodexCommand(argv, codex...):
			return pfmengine.Codex
		case gather.IsOpenCodeCommand(argv, machine.OpenCode.Binary):
			return pfmengine.OpenCode
		case gather.IsOMPCommand(argv, machine.OMP.Binary):
			return pfmengine.OMP
		}
		return ""
	}
}

// opensChat reports whether engine, started with args, is a chat with a person in its terminal.
func opensChat(engine pfmengine.ID, args []string) bool {
	switch engine {
	case pfmengine.Claude:
		kind, _ := claudelaunch.KindOf(args)
		return kind == claudelaunch.KindChat
	case pfmengine.Codex:
		return pfmengine.CodexOpensScreen(args)
	case pfmengine.OpenCode:
		return pfmengine.OpenCodeOpensScreen(args)
	case pfmengine.OMP:
		return pfmengine.OMPOpensScreen(args)
	}
	return false
}

// headlessVerbs are the words by which each engine answers one prompt and ends.
var headlessVerbs = []string{"-p", "--print", "exec", "run"}

// chatHost is the program a process hosts a chat as: a Herdr seat-host (its seat), a chat's tmux server, or a
// turn crosschat runs without a terminal.
func (table *table) chatHost(
	one *process, engineOf func([]string) pfmengine.ID,
) (seat string, hosts bool) {
	if seat, found := gather.SeatHostID(one.argv); found {
		return seat, true
	}
	if label, socket, isTmux := pfmtmux.NamedServer(one.argv); isTmux && one.command == "tmux: server" {
		if socket != "" {
			label = filepath.Base(socket)
		}
		_, known := pfmengine.FromSocket(label)
		return "", known
	}
	parent := table.processes[one.parent]
	if parent == nil || parent.program() != "crosschat" {
		return "", false
	}
	// An engine may stand behind a shell and a script runner.
	for depth, look := 0, one; depth < 3; depth++ {
		if engineOf(look.argv) != "" {
			return "", slices.ContainsFunc(look.argv[1:], func(word string) bool {
				return slices.Contains(headlessVerbs, word)
			})
		}
		if len(look.below) != 1 {
			break
		}
		look = look.below[0]
	}
	return "", false
}

// paneHosts are the chats of the Herdr panes that no process of table.apart hosts: each hangs on its engine, or on
// the crosschat that runs a Codex screen beside its app server. What an engine started is that chat's own.
func (table *table) paneHosts(engineOf func([]string) pfmengine.ID) []*process {
	var hosts []*process
	for _, server := range table.ordered {
		if !isHerdrServer(server) {
			continue
		}
		server.tree(func(one *process) bool {
			if _, told := table.apart[one]; told {
				return true
			}
			engine := engineOf(one.argv)
			if engine != "" && opensChat(engine, one.argv[1:]) ||
				one.program() == "crosschat" && slices.Contains(one.argv, pfmengine.CodexScreenVerb) {
				hosts = append(hosts, one)
				return true
			}
			return engine != ""
		})
	}
	return hosts
}

type ownership int

const (
	ours    ownership = iota
	theirs            // another install's: a job of the chat it runs in
	unknown           // no install's mark: an older chat, left alone with all it runs
)

// owner tells whose chat host is. A tmux server's environment is that of whatever started it, so its own
// children speak for it too.
func (table *table) owner(install gather.Install, host *process) (ownership, error) {
	candidates := []*process{host}
	if _, _, isTmux := pfmtmux.NamedServer(host.argv); isTmux {
		candidates = append(candidates, host.below...)
	}
	owner := unknown
	for _, one := range candidates {
		mine, known, err := table.owned(install, one)
		if err != nil {
			return unknown, err
		}
		if !known {
			continue
		}
		if mine {
			return ours, nil
		}
		if environment, err := table.environ(one); err != nil {
			return unknown, err
		} else if environment[paths.EnvInstallMark] != "" {
			owner = theirs
		}
	}
	return owner, nil
}

// paneOwner tells whose chat a host in a Herdr pane is. Herdr passes on no mark, so one without is of the install
// at its home.
func (table *table) paneOwner(install gather.Install, host *process) (ownership, error) {
	environment, err := table.environ(host)
	switch mark := paths.InstallMarkOf(environment); mark {
	case "":
		return unknown, err
	case install.Mark:
		return ours, nil
	}
	return theirs, nil
}
