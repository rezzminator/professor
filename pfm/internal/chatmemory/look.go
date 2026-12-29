package chatmemory

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"
)

const (
	// sweepInterval is the most time between two sweeps, the passes that read every process and every limit. A
	// pass between them reads only what may have changed in a way that cannot wait: see glance.
	sweepInterval = 30 * time.Second
	// youngAge is how long a new process is read again, at each doubling of its age and at youngAge: it is forked as a copy of
	// its parent and becomes what it is, or loses that parent, a moment later.
	youngAge = 10 * time.Second
)

// look is what the pass before saw, which the next one goes on with.
type look struct {
	table  *table           // nil makes the next pass a sweep
	scopes map[string]*held // every chat scope listed, nil for one whose limits or parts were changed since
	chats  []*chat
	limit  uint64
	swept  time.Time // when the last sweep began
	wake   time.Time // when what a chat left behind is due next, zero for never
	young  map[int]youth
}

// sweepDue reports that this pass must read everything: by the time, or because a chat's host or engine ended.
func (keeper *Keeper) sweepDue(limit uint64, now time.Time) bool {
	last := &keeper.last
	if last.table == nil || keeper.Only != 0 || last.limit != limit || now.Before(last.swept) ||
		now.Sub(last.swept) >= sweepInterval || !last.wake.IsZero() && !now.Before(last.wake) {
		return true
	}
	return slices.ContainsFunc(last.chats, func(chat *chat) bool {
		return !last.table.sure(chat.host) || chat.engine != nil && !last.table.sure(chat.engine)
	})
}

// sure reports a process that is provably still there.
func (table *table) sure(one *process) bool {
	same, err := table.still(one)
	return same && err == nil
}

// scopesChanged reports a scope that ended, or one with a kill to name: that takes every process as it is.
func (keeper *Keeper) scopesChanged(found map[string]held) bool {
	for name := range keeper.last.scopes {
		if _, exists := found[name]; !exists {
			return true
		}
	}
	for name, has := range found {
		if state := keeper.scopes[name]; state != nil && (has.Kills > state.kills || state.owed > 0) {
			return true
		}
	}
	return false
}

// see is the chat scopes there are and the processes, all read anew when the pass is a sweep. Either is nil where
// it cannot be read at all, which makes the next pass a sweep.
func (keeper *Keeper) see(limit uint64) (map[string]held, *table) {
	now, last := keeper.Clock.Now(), &keeper.last
	born, known, err := keeper.born()
	keeper.fault(err)
	last.watchBirths(born, now)
	keeper.sweeping = !known || err != nil || keeper.sweepDue(limit, now)
	before := last.table
	last.table = nil // until all is seen
	// The kill counts are read before the table: a process still in the table may be the one just killed.
	var found map[string]held
	if !keeper.sweeping {
		found, err = listScopes(keeper.Groups, keeper.UID, last.scopes)
		if err != nil || keeper.scopesChanged(found) {
			keeper.sweeping = true
		}
	}
	if keeper.sweeping {
		found, err = listScopes(keeper.Groups, keeper.UID, nil)
		keeper.fault(err)
	}
	if found == nil {
		return nil, nil
	}
	last.scopes = make(map[string]*held, len(found))
	for name, has := range found {
		last.scopes[name] = &has
	}
	if keeper.sweeping {
		last.table, err = readTable(keeper.Groups, keeper.UID)
		last.swept, last.limit = now, limit
		last.sweptAll(now)
	} else {
		last.table, err = keeper.glance(before, born, found, limit)
	}
	keeper.fault(err)
	if last.table == nil {
		return found, nil
	}
	last.watch(last.table.unread, now)
	if keeper.sweeping {
		for _, one := range last.table.ordered {
			if before == nil || !before.alive(one.processKey) {
				last.watch([]int{one.pid}, now)
			}
		}
	}
	return found, last.table
}

// glance is the table before with only these processes read again: the young that are due, but for a chat's that
// did not change; those of a chat whose engine is not there yet, and the programs right below a carrier, a pane's
// shell among them, for either may become an engine or a chat's host; what a newborn outside every chat hangs on,
// which may have become a host; and, for what they hold, those of a scope above half the limit.
func (keeper *Keeper) glance(before *table, born []int, found map[string]held, limit uint64) (*table, error) {
	now, due, calm := keeper.Clock.Now(), []int{}, map[int]bool{}
	for _, chat := range keeper.last.chats {
		for _, one := range chat.members {
			if chat.engine == nil {
				due = append(due, one.pid)
			} else {
				calm[one.pid] = true
			}
		}
	}
	for pid, one := range keeper.last.young {
		if now.Before(one.due) {
			continue
		}
		keeper.last.young[pid] = one.read(now)
		if !calm[pid] || !before.unchanged(before.processes[pid]) {
			due = append(due, pid)
		}
	}
	for _, carrier := range before.carriers {
		for _, one := range carrier.below {
			if !before.apart[one] {
				due = append(due, one.pid)
			}
		}
	}
	climbs := map[int]bool{} // whose parent is read too
	for _, pid := range born {
		climbs[pid] = true
	}
	next := newTable(before.procs)
	var faults []error
	seen := map[int]bool{}
	for index := 0; index < len(due); index++ {
		pid := due[index]
		if seen[pid] {
			continue
		}
		seen[pid] = true
		there, err := next.read(keeper.Groups, pid, keeper.UID)
		faults = append(faults, err)
		if !there {
			delete(keeper.last.young, pid)
		}
		if one := next.processes[pid]; one != nil && climbs[pid] && before.processes[one.parent] != nil &&
			!calm[one.parent] {
			due, climbs[one.parent] = append(due, one.parent), true
		}
	}
	for _, one := range before.ordered {
		if seen[one.pid] {
			continue
		}
		if limit != 0 && found[unitOf(one.group, keeper.UID)].Held > limit/2 {
			there, err := keeper.measure(before, one)
			if err != nil {
				faults = append(faults, fmt.Errorf("read pid %d: %w", one.pid, err))
				next.unread = append(next.unread, one.pid)
			}
			if !there {
				continue
			}
		}
		one.fresh, one.below = false, nil
		next.add(one)
	}
	slices.SortFunc(next.ordered, func(left, right *process) int { return left.pid - right.pid })
	next.link()
	return next, errors.Join(faults...)
}

// measure reads again what one holds; there is false once it ended or cannot be read.
func (keeper *Keeper) measure(table *table, one *process) (there bool, err error) {
	status, err := keeper.Groups.Status(one.pid)
	if errors.Is(err, fs.ErrNotExist) || err == nil && status.Zombie {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	one.bytes = status.Bytes
	return table.still(one)
}

// changed notes that scope name's limits or parts are no longer what the listing says.
func (keeper *Keeper) changed(name string) {
	if _, listed := keeper.last.scopes[name]; listed {
		keeper.last.scopes[name] = nil
	}
}
