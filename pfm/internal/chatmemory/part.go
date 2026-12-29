package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// The two groups of a chat's scope. The memory of a killed job takes a moment to come back; in that moment the
// kernel kills again at the next allocation in the same group, so the engine must not share the jobs' group.
const (
	chatPart = "chat" // the chat's host and engine, and its own pfm and crosschat programs
	jobsPart = "jobs" // all else the chat runs, held to the limit
)

// splitTries bounds the looks for processes forked while their scope is emptied.
const splitTries = 20

// room is what a scope may hold beyond the jobs' limit, for the engine and the chat's own programs.
func room(limit uint64) uint64 { return max(1<<30, limit/8) }

// partOf is the part of its chat's scope one belongs in, and the kill score it gets there; chat is nil for what
// an ended chat left.
func (table *table) partOf(chat *chat, one *process) (part string, score int) {
	if chat != nil && chat.spared[one] {
		return chatPart, 0
	}
	if executables, ok := table.procs.(gather.ProcExecutable); ok {
		if one.helper == nil {
			// A program file the kernel withholds, or of a process that ended, is not one of ours.
			executable, err := executables.Executable(one.pid)
			helper := err == nil && table.own(executable)
			one.helper = &helper
		}
		if *one.helper {
			return chatPart, helperScore
		}
	}
	return jobsPart, jobScore
}

// partHolding is the part of scope name that group is or lies in, "" for neither.
func partHolding(group, name string) string {
	_, below, _ := strings.Cut(group, "/"+name+"/")
	part, _, _ := strings.Cut(below, "/")
	if part != chatPart && part != jobsPart {
		return ""
	}
	return part
}

// split makes the two parts of scope name and moves all that runs in the scope itself into them, for only then
// can one have a limit of its own; what a crash left half done is finished. Where it cannot be done the whole
// scope stays under the one limit.
func (keeper *Keeper) split(table *table, chat *chat, name string, found map[string]held) bool {
	if err := keeper.trySplit(table, chat, name); err != nil {
		keeper.fault(fmt.Errorf("%s holds its jobs and its engine under one limit, so a job that passes it may "+
			"take others with it: %w", name, err))
		return false
	}
	has := found[name]
	has.jobs = &gather.GroupMemory{} // hold reads what the kernel gave it
	found[name] = has
	return true
}

func (keeper *Keeper) trySplit(table *table, chat *chat, name string) error {
	keeper.changed(name)
	group := scopeGroup(keeper.UID, name)
	if keeper.Preview { // the scope may not be there
		keeper.log("would split %s into %s and %s", name, chatPart, jobsPart)
		for _, one := range table.ordered {
			if one.group == group {
				part, _ := table.partOf(chat, one)
				if err := keeper.enter(one, name, part); err != nil {
					return err
				}
			}
		}
		return keeper.Groups.CountMemoryBelow(group)
	}
	for _, part := range []string{chatPart, jobsPart} {
		if err := keeper.Groups.MakeGroup(group + "/" + part); err != nil {
			return err
		}
	}
	var err error
	for range splitTries {
		pids, readErr := keeper.Groups.Processes(group)
		if readErr != nil {
			return readErr
		}
		for _, pid := range pids {
			one := table.processes[pid]
			if one == nil { // forked since the table was read, most likely a job
				err = keeper.enterFork(pid, name)
			} else {
				part, _ := table.partOf(chat, one)
				err = keeper.enter(one, name, part)
			}
			if err != nil {
				return err
			}
		}
		if err = keeper.Groups.CountMemoryBelow(group); !errors.Is(err, gather.ErrGroupInUse) {
			return err
		}
	}
	return err
}

// sort moves what runs in the wrong part of chat's scope: every program is born beside the one that starts it.
func (keeper *Keeper) sort(table *table, chat *chat, inside []*process) {
	name := chat.scope()
	for _, one := range inside {
		if table.foreign(one, chat) {
			continue
		}
		if part, _ := table.partOf(chat, one); partHolding(one.group, name) != part {
			keeper.fault(keeper.enter(one, name, part))
		}
	}
}

// hold puts scope name to limit as it is now.
func (keeper *Keeper) hold(ctx context.Context, name string, has held, limit uint64) {
	exists, err := true, error(nil)
	if keeper.last.scopes[name] == nil {
		has, exists, err = readScope(keeper.Groups, keeper.UID, name, nil)
	}
	if keeper.Preview && err == nil && has.jobs == nil {
		has.jobs = &gather.GroupMemory{}
		if !exists { // made with its own limits
			exists, has.Max = true, limit+room(limit)
		}
	}
	if err != nil || !exists {
		keeper.fault(err)
		return
	}
	whole, jobs := limit, limit
	if has.jobs != nil {
		whole += room(limit)
		if jobs, err = keeper.jobsLimit(name, limit, has); err != nil {
			keeper.fault(err)
			return
		}
	}
	keeper.limitScope(ctx, name, has, whole, jobs, 0)
}

// limitScope is limitScope with the change noted.
func (keeper *Keeper) limitScope(ctx context.Context, name string, has held, whole, jobs, swap uint64) {
	if !has.limited(whole, jobs, swap) {
		keeper.changed(name)
		keeper.fault(limitScope(ctx, keeper.Runner, keeper.Groups, keeper.UID, name, has, whole, jobs, swap))
	}
}

// jobsLimit is limit less what the rest of scope name holds beyond half its room, so that the jobs meet their
// limit before the scope meets its own. What a job took before it was moved stays charged to that rest.
func (keeper *Keeper) jobsLimit(name string, limit uint64, has held) (uint64, error) {
	if has.Held-min(has.Held, has.jobs.Held) <= room(limit)/2 {
		return limit, nil // the rest cannot hold more that stays than it holds at all
	}
	group := scopeGroup(keeper.UID, name)
	whole, err := keeper.Groups.Unreclaimable(group)
	jobs := uint64(0)
	if err == nil {
		jobs, err = keeper.Groups.Unreclaimable(group + "/" + jobsPart)
	}
	if keeper.Preview && errors.Is(err, fs.ErrNotExist) {
		return limit, nil // a part the preview did not make
	}
	if err != nil {
		return 0, err
	}
	return shareOfJobs(limit, whole-min(whole, jobs), has.jobs.Held, keeper.newcomers[name]), nil
}

// shareOfJobs is what the jobs, which hold held, may hold while the rest of the scope holds rest and the largest
// job that just came from there holds newcomer.
func shareOfJobs(limit, rest, held, newcomer uint64) uint64 {
	const step = 1 << 20 // the kernel counts in pages
	most := limit + room(limit)/2
	share := min(limit, most-min(most, rest))
	if newcomer > rest/2 {
		// The rest is mostly the newcomer's. Its own next growth is what must fail: a limit under what the
		// jobs hold now would kill the others at once.
		share = max(share, min(limit, held+step))
	}
	return share &^ (step - 1)
}

// limited reports the limits a scope has as whole for itself and jobs for its jobs.
func (has held) limited(whole, jobs, swap uint64) bool {
	return has.Max == whole && has.SwapMax == swap &&
		(has.jobs == nil || has.jobs.Max == jobs && has.jobs.SwapMax == swap)
}

// limitScope puts scope name, which has limits already, to whole and its jobs to jobs; no call and no write where
// they stand. The jobs meet a lower limit before the scope does, a higher one after it.
func limitScope(
	ctx context.Context, runner servicemanager.Runner, groups gather.Cgroups, uid int, name string,
	has held, whole, jobs, swap uint64,
) error {
	steps := []func() error{
		func() error {
			if has.jobs == nil || has.jobs.Max == jobs && has.jobs.SwapMax == swap {
				return nil
			}
			return groups.LimitMemory(scopeGroup(uid, name)+"/"+jobsPart, jobs, swap)
		},
		func() error {
			if has.Max == whole && has.SwapMax == swap {
				return nil
			}
			return servicemanager.SetUnitProperties(ctx, runner, name, limits(whole, swap)...).Err()
		},
	}
	if whole > has.Max {
		steps[0], steps[1] = steps[1], steps[0]
	}
	if err := errors.Join(steps[0](), steps[1]()); err != nil {
		return fmt.Errorf("limit %s: %w", name, err)
	}
	return nil
}
