package chatmemory

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Coverage is one live chat and whether the limit holds it.
type Coverage struct {
	Host int    // the pid of the process it hangs on
	Seat string // its Herdr seat, "" elsewhere
	Chat string // crosschat's id of it, "" when it has none
	// Gap says what is missing, "" for a chat the limit holds.
	Gap string
}

// ChatsHeld tells of each live chat of runtime's install whether its configured limit holds it. With an error the
// list is not to be believed.
func ChatsHeld(
	runtime config.Runtime, groups gather.Cgroups, env paths.Env, clk clock.Clock, uid int,
) ([]Coverage, error) {
	limit := uint64(runtime.Config.Chat.MemoryLimitGB) << 30
	found, err := listScopes(groups, uid, nil)
	if err != nil {
		return nil, err
	}
	table, err := readTable(groups, uid)
	if err != nil {
		return nil, err
	}
	chats, err := table.chats(runtime)
	if err != nil {
		return nil, err
	}
	table.own = ownPrograms(runtime.Paths.Home, env)
	inside := table.inside(uid)
	covered := make([]Coverage, len(chats))
	var faults []error
	for index, chat := range chats {
		scope := chat.scope()
		has, exists := found[scope]
		gap := ""
		switch {
		case !inUnit(chat.host.group, chat.scope()):
			gap = "it runs outside its memory scope, in " + chat.host.group
		case chat.engine != nil && !inUnit(chat.engine.group, chat.scope()):
			gap = "its engine runs outside its memory scope, in " + chat.engine.group
		case !exists:
			faults = append(faults, fmt.Errorf("%s came after its scope was read", chat.scope()))
		case has.jobs == nil:
			gap = scope + " holds its jobs and its engine under one limit"
		case has.jobs.Max > limit:
			gap = fmt.Sprintf("%s of %s has memory.max %s", jobsPart, scope, size(has.jobs.Max))
		case has.jobs.SwapMax != 0:
			gap = fmt.Sprintf("%s of %s has memory.swap.max %s", jobsPart, scope, size(has.jobs.SwapMax))
		case has.Max > limit+room(limit):
			gap = fmt.Sprintf("%s has memory.max %s", scope, size(has.Max))
		case has.SwapMax != 0:
			gap = fmt.Sprintf("%s has memory.swap.max %s", scope, size(has.SwapMax))
		default:
			gap, err = table.misplaced(chat, inside[scope], clk.Now().Add(-settledAge))
			if err != nil {
				faults = append(faults, err)
			}
		}
		covered[index] = Coverage{Host: chat.host.pid, Seat: chat.seat, Chat: chat.id(), Gap: gap}
	}
	return covered, errors.Join(faults...)
}

// settledAge is when a process is in its part: two passes, their own time and the second its birth is rounded to.
const settledAge = 3 * restInterval

// misplaced names one process of chat that is older than settled and still in the wrong part of its scope.
func (table *table) misplaced(chat *chat, inside []*process, settled time.Time) (string, error) {
	births, ok := table.procs.(gather.ProcBirth)
	if !ok {
		return "", errors.New("the process table tells no births")
	}
	for _, one := range inside {
		part, _ := table.partOf(chat, one)
		holding := partHolding(one.group, chat.scope())
		if holding == part || table.foreign(one, chat) {
			continue
		}
		born, err := births.Birth(one.pid)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("when pid %d began: %w", one.pid, err)
		}
		if born < settled.Unix() {
			return fmt.Sprintf("pid %d (%q) runs outside the %s of %s", one.pid, one.program(), part, chat.scope()), nil
		}
	}
	return "", nil
}

func size(bytes uint64) string {
	if bytes == gather.NoLimit {
		return "max"
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
}
