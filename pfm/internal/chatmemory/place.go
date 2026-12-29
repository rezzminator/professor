package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

const (
	moveTries = 5
	moveBound = 5 * time.Second
	movePoll  = 20 * time.Millisecond
)

// place moves what of chat is not in its scope into it, making the scope with its first processes and splitting
// it. A process in another unit of the user manager than the chat was started in was put there on purpose, and
// stays.
func (keeper *Keeper) place(
	ctx context.Context, table *table, chat *chat, found map[string]held, limit uint64,
) {
	name := chat.scope()
	has, exists := found[name]
	split := has.jobs != nil || exists && keeper.split(table, chat, name, found)
	if !inUnit(chat.host.group, name) {
		keeper.origins[name] = unitOf(chat.host.group, keeper.UID)
	}
	origin := keeper.origins[name]
	astray, count := map[string][]*process{}, 0 // by the part to go to, "" while there is none
	for _, one := range chat.members {
		unit := unitOf(one.group, keeper.UID)
		placed := strings.HasPrefix(unit, scopePrefix) || strings.HasPrefix(unit, sharedPrefix)
		if !inUnit(one.group, name) && (unit == "" || placed || unit == origin) {
			part := ""
			if split {
				part, _ = table.partOf(chat, one)
			}
			astray[part], count = append(astray[part], one), count+1
		}
	}
	if count == 0 {
		return
	}
	made := false
	for _, part := range []string{"", chatPart, jobsPart} {
		if len(astray[part]) == 0 {
			continue
		}
		below := ""
		if split {
			below = "/" + part
		}
		again, err := keeper.move(ctx, name, below, astray[part], exists, limits(limit+room(limit), 0))
		if err != nil {
			keeper.fault(fmt.Errorf("chat %s is not limited: %w", chat.label(), err))
			return
		}
		if again {
			made, exists, found[name] = true, true, held{}
			split = keeper.split(table, chat, name, found)
		}
	}
	switch {
	case !made:
		keeper.log("chat %s: %d more processes in %s", chat.label(), count, name)
	case keeper.enforced:
		keeper.log("chat %s: %d processes in %s, limit %d GB", chat.label(), count, name, limit>>30)
	default:
		keeper.log("chat %s: %d processes in %s, limit %d GB; what a process held before this move stays "+
			"charged to its old group, so only its growth from now on counts", chat.label(), count, name, limit>>30)
	}
	if made {
		keeper.remake(table, chat, limit)
	}
}

// enterFork moves pid, which scope name got after the table was read, into the jobs: a newcomer like any other.
func (keeper *Keeper) enterFork(pid int, name string) error {
	status, err := keeper.Groups.Status(pid)
	if err == nil {
		keeper.newcomers[name] = max(keeper.newcomers[name], status.Bytes)
	} else if !errors.Is(err, fs.ErrNotExist) {
		keeper.fault(fmt.Errorf("weigh the memory of pid %d: %w", pid, err))
	}
	return keeper.Groups.Enter(pid, scopeGroup(keeper.UID, name)+"/"+jobsPart)
}

// enter moves one, which runs in scope name, into its part.
func (keeper *Keeper) enter(one *process, name, part string) error {
	if keeper.gone(one) {
		return nil // its pid may be another's by now
	}
	group := scopeGroup(keeper.UID, name) + "/" + part
	if err := keeper.Groups.Enter(one.pid, group); err != nil {
		return fmt.Errorf("move pid %d into %s of %s: %w", one.pid, part, name, err)
	}
	one.group = group
	if part == jobsPart {
		keeper.newcomers[name] = max(keeper.newcomers[name], one.bytes)
	}
	return nil
}

// free takes what several chats share out of the one chat's scope it was started in.
func (keeper *Keeper) free(ctx context.Context, table *table, carrier *process) {
	var inside []*process
	for _, one := range carrier.tree(func(below *process) bool { return table.apart[below] }) {
		if strings.HasPrefix(unitOf(one.group, keeper.UID), scopePrefix) {
			inside = append(inside, one)
		}
	}
	name := fmt.Sprintf("%s%d-%d%s", sharedPrefix, carrier.pid, carrier.start, scopeSuffix)
	if len(inside) > 0 {
		if _, err := keeper.move(ctx, name, "", inside, false, nil); err != nil {
			keeper.fault(fmt.Errorf("%s, which several chats share, is still under one chat's limit: %w",
				carrier.program(), err))
			return
		}
		keeper.log(
			"%s (pid %d), which several chats share, is in %s, without a limit",
			carrier.program(),
			carrier.pid,
			name,
		)
		for _, one := range inside {
			keeper.fault(keeper.spare(one))
		}
	}
}

// move puts processes into the scope name, into its group below ("" itself), and waits until the kernel has them
// there: systemd answers before that. A scope that does not exist is made with properties, the processes right in
// it; made reports that.
func (keeper *Keeper) move(
	ctx context.Context, name, below string, moving []*process, exists bool, properties []servicemanager.Property,
) (made bool, err error) {
	moving = slices.Clone(moving)
	keeper.changed(name)
	for range moveTries {
		if moving = slices.DeleteFunc(moving, keeper.gone); len(moving) == 0 {
			return made, nil
		}
		pids := make([]int, len(moving))
		for index, one := range moving {
			pids[index] = one.pid
		}
		if exists {
			err = servicemanager.AttachToScope(ctx, keeper.Runner, name, below, pids).Err()
		} else {
			err = servicemanager.StartScope(ctx, keeper.Runner, name, pids, keeper.unitProperties(properties)...).Err()
		}
		if err == nil {
			if !exists {
				below = ""
			}
			return !exists, keeper.await(ctx, name, below, moving)
		}
		text := err.Error()
		switch {
		case !exists && !keeper.noPolicy && strings.Contains(text, "OOMPolicy"):
			keeper.noPolicy = true // systemd before 253
		case !exists && strings.Contains(text, "already"):
			exists = true
		case exists && strings.Contains(text, "not loaded"):
			exists = false
		case !slices.ContainsFunc(moving, keeper.gone):
			return false, err
		}
	}
	return false, err
}

func (keeper *Keeper) unitProperties(limits []servicemanager.Property) []servicemanager.Property {
	properties := []servicemanager.Property{servicemanager.TextProperty("Slice", slice)}
	if !keeper.noPolicy {
		// The user manager's own default, stop, ends the whole chat at the first kill.
		properties = append(properties, servicemanager.TextProperty("OOMPolicy", "continue"))
	}
	return append(append(properties, limits...),
		servicemanager.NumberProperty("CPUWeight", scopeWeight),
		servicemanager.NumberProperty("TasksMax", gather.NoLimit),
		servicemanager.TextProperty("CollectMode", "inactive-or-failed"))
}

// gone reports a process that ended since the table was read.
func (keeper *Keeper) gone(one *process) bool {
	if keeper.Preview {
		return false
	}
	now, err := readProcess(keeper.Groups, gather.RealProcFS{Root: keeper.Groups.Proc}, one.pid, keeper.UID)
	return errors.Is(err, fs.ErrNotExist) ||
		err == nil && (now == nil || now.stranger || now.processKey != one.processKey)
}

func (keeper *Keeper) await(ctx context.Context, name, below string, moving []*process) error {
	if keeper.Preview {
		for _, one := range moving {
			one.group = scopeGroup(keeper.UID, name) + below
		}
		return nil
	}
	ctx, cancel := clock.WithTimeout(ctx, keeper.Clock, clock.Bound(moveBound))
	defer cancel()
	for {
		moving = slices.DeleteFunc(moving, func(one *process) bool {
			now, err := keeper.Groups.GroupOf(one.pid)
			if err == nil && inUnit(now, name) {
				one.group = now
				return true
			}
			return keeper.gone(one)
		})
		if len(moving) == 0 {
			return nil
		}
		if err := keeper.Clock.Sleep(ctx, movePoll); err != nil {
			return fmt.Errorf("systemd took the move into %s, but %d processes, pid %d the first, are not in it: %w",
				name, len(moving), moving[0].pid, err)
		}
	}
}
