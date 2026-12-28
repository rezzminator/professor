package chatmemory

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// chat is one live chat: the process it hangs on and all that runs for it.
type chat struct {
	host   *process
	engine *process // nil while none runs
	seat   string   // its Herdr seat, "" elsewhere
	tmux   bool     // its host is its own tmux server
	// environ is what names the chat: its engine's environment, the seat-host's where there is no engine.
	environ map[string]string
	members []*process
	spared  map[*process]bool // the host, the engine and what stands between them
}

func (chat *chat) scope() string {
	return fmt.Sprintf("%s%d-%d.scope", scopePrefix, chat.host.pid, chat.host.start)
}

func (chat *chat) id() string { return chat.environ[paths.EnvCrosschatChat] }

func (chat *chat) label() string {
	return cmp.Or(chat.id(), chat.seat, fmt.Sprintf("of pid %d", chat.host.pid))
}

// engineMatcher tells an engine's command line by the programs machine starts.
func engineMatcher(machine config.Config) func(argv []string) bool {
	claude, codex := []string{machine.Claude.Binary}, []string{machine.Codex.Binary}
	for _, account := range machine.Accounts {
		claude = append(claude, machine.EffectiveClaude(account.ID).Binary)
	}
	for _, account := range machine.CodexAccounts {
		codex = append(codex, machine.EffectiveCodex(account.ID).Binary)
	}
	return func(argv []string) bool {
		return gather.IsClaudeCommand(argv, claude...) || gather.IsCodexCommand(argv, codex...) ||
			gather.IsOpenCodeCommand(argv, machine.OpenCode.Binary)
	}
}

// headlessVerbs are the words by which each engine answers one prompt and ends.
var headlessVerbs = []string{"-p", "--print", "exec", "run"}

// chatHost is the program a process hosts a chat as: a Herdr seat-host (its seat), a chat's tmux server, or a
// turn crosschat runs without a terminal.
func (table *table) chatHost(one *process, isEngine func([]string) bool) (seat string, hosts bool) {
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
		if isEngine(look.argv) {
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
		environment, err := table.environ(one)
		if err != nil {
			return unknown, err
		}
		if environment == nil {
			continue
		}
		owned, err := install.Owns(table.procs, gather.Identity{PID: one.pid})
		if gather.IsGone(err) {
			continue
		}
		if err != nil {
			return unknown, err
		}
		if same, err := table.still(one); err != nil {
			return unknown, err
		} else if !same {
			continue
		}
		if owned {
			return ours, nil
		}
		if environment[paths.EnvInstallMark] != "" {
			owner = theirs
		}
	}
	return owner, nil
}

// chats finds this install's live chats and what runs for each, and sets the table's carriers. A process
// that cannot be told is named in the error.
func (table *table) chats(runtime config.Runtime) ([]*chat, error) {
	isEngine := engineMatcher(runtime.Config)
	install := gather.InstallAt(runtime.Paths.Home)
	var chats []*chat
	var faults []error
	apart := map[*process]bool{}
	table.apart = apart
	for _, one := range table.ordered {
		if isHerdrServer(one) {
			apart[one] = true
			continue
		}
		seat, hosts := table.chatHost(one, isEngine)
		if !hosts {
			continue
		}
		owner, err := table.owner(install, one)
		if err != nil {
			faults = append(faults, fmt.Errorf("whose chat pid %d hosts: %w", one.pid, err))
		}
		apart[one] = owner != theirs
		if owner == ours {
			_, _, isTmux := pfmtmux.NamedServer(one.argv)
			chats = append(chats, &chat{host: one, seat: seat, tmux: isTmux && seat == ""})
		}
	}
	for _, chat := range chats {
		faults = append(faults, table.describe(chat, isEngine, func(one *process) bool { return apart[one] }))
	}
	faults = append(faults, table.adopt(chats))
	return chats, errors.Join(faults...)
}

// describe finds chat's engine, the first below its host, what names it, and its own tree.
func (table *table) describe(chat *chat, isEngine func([]string) bool, apart func(*process) bool) error {
	chat.members = chat.host.tree(apart)
	chat.spared = map[*process]bool{chat.host: true}
	for _, one := range chat.members {
		if isEngine(one.argv) {
			chat.engine = one
			break
		}
	}
	if chat.engine == nil {
		for _, one := range chat.host.below {
			chat.spared[one] = !apart(one)
		}
	} else {
		for one := chat.engine; one != chat.host; one = table.processes[one.parent] {
			chat.spared[one] = true
		}
	}
	var err error
	if chat.engine != nil {
		chat.environ, err = table.environ(chat.engine)
	}
	// A tmux server's environment names the chat that started it, never its own.
	if err == nil && chat.seat != "" && chat.environ[paths.EnvCrosschatChat] == "" {
		var host map[string]string
		if host, err = table.environ(chat.host); host != nil {
			chat.environ = host
		}
	}
	return err
}
