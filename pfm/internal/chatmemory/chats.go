package chatmemory

import (
	"cmp"
	"errors"
	"fmt"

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
	// environ is what names the chat: its engine's environment, the seat-host's where that names none.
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

// chats finds this install's live chats and what runs for each, and sets the table's carriers. A process
// that cannot be told is named in the error.
func (table *table) chats(runtime config.Runtime) ([]*chat, error) {
	engineOf := engineMatcher(runtime.Config)
	install := gather.InstallAt(runtime.Paths.Home)
	var chats []*chat
	var faults []error
	apart := map[*process]bool{}
	table.apart = apart
	hosted := func(one *process, seat string, owner ownership, err error) {
		if err != nil {
			faults = append(faults, fmt.Errorf("whose chat pid %d hosts: %w", one.pid, err))
		}
		apart[one] = owner != theirs
		if owner == ours {
			_, _, isTmux := pfmtmux.NamedServer(one.argv)
			chats = append(chats, &chat{host: one, seat: seat, tmux: isTmux && seat == ""})
		}
	}
	for _, one := range table.ordered {
		if isHerdrServer(one) {
			apart[one] = true
			continue
		}
		if seat, hosts := table.chatHost(one, engineOf); hosts {
			owner, err := table.owner(install, one)
			hosted(one, seat, owner, err)
		}
	}
	for _, one := range table.paneHosts(engineOf) {
		owner, err := table.paneOwner(install, one)
		hosted(one, "", owner, err)
	}
	for _, chat := range chats {
		faults = append(faults, table.describe(chat, engineOf, func(one *process) bool { return apart[one] }))
	}
	faults = append(faults, table.adopt(chats))
	return chats, errors.Join(faults...)
}

// describe finds chat's engine, its host itself or the first below it, what names it, and its own tree.
func (table *table) describe(
	chat *chat, engineOf func([]string) pfmengine.ID, apart func(*process) bool,
) error {
	chat.members = chat.host.tree(apart)
	chat.spared = map[*process]bool{chat.host: true}
	for _, one := range chat.members {
		if engineOf(one.argv) != "" {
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
