package chatmemory

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

const (
	// slice holds every scope; a dash in its name would nest it in another slice.
	slice        = "pfmchats.slice"
	scopePrefix  = "pfmchat-"
	sharedPrefix = "pfmshared-" // what several chats share: no limit
	scopeSuffix  = ".scope"
	scopeWeight  = 100
)

func sliceGroup(uid int) string { return servicemanager.UserManagerGroup(uid) + "/" + slice }

func scopeGroup(uid int, name string) string { return sliceGroup(uid) + "/" + name }

// inUnit reports whether group is the unit's or one a program made below it.
func inUnit(group, unit string) bool { return slices.Contains(strings.Split(group, "/"), unit) }

// unitOf is the unit of uid's user manager that holds group, "" for a group outside it.
func unitOf(group string, uid int) string {
	below, found := strings.CutPrefix(group, servicemanager.UserManagerGroup(uid)+"/")
	if !found {
		return ""
	}
	for element := range strings.SplitSeq(below, "/") {
		if strings.HasSuffix(element, ".service") || strings.HasSuffix(element, scopeSuffix) {
			return element
		}
	}
	return ""
}

// listScopes is the memory of every chat scope there is, empty where no chat has one yet, nil with an error
// where they cannot be read. The limits and parts of one in known are taken from there.
func listScopes(groups gather.Cgroups, uid int, known map[string]*held) (map[string]held, error) {
	if err := groups.Mounted(); err != nil {
		return nil, err
	}
	names, err := groups.Children(sliceGroup(uid))
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := groups.Children(servicemanager.UserManagerGroup(uid)); err != nil {
			return nil, fmt.Errorf("no systemd user manager runs for uid %d: %w", uid, err)
		}
		return map[string]held{}, nil
	}
	if err != nil {
		return nil, err
	}
	found := map[string]held{}
	var faults []error
	for _, name := range names {
		if !strings.HasPrefix(name, scopePrefix) || !strings.HasSuffix(name, scopeSuffix) {
			continue
		}
		has, exists, err := readScope(groups, uid, name, known[name])
		if err != nil {
			faults = append(faults, err)
		} else if exists {
			found[name] = has
		}
	}
	return found, errors.Join(faults...)
}

// held is the memory of one chat's scope, everything in it counted, and of its jobs alone.
type held struct {
	gather.GroupMemory
	jobs *gather.GroupMemory // nil while the scope is not split
}

// readScope is the memory of scope name; exists is false once it has ended. With known, what was read of it before,
// only what changes by itself is read: what it and its jobs hold, and its kills.
func readScope(groups gather.Cgroups, uid int, name string, known *held) (has held, exists bool, err error) {
	group := scopeGroup(uid, name)
	whole, part := groups.Memory, groups.Memory
	if known != nil && known.jobs != nil {
		whole = func(group string) (gather.GroupMemory, error) { return groups.MemoryUnder(group, known.GroupMemory) }
		part = func(group string) (gather.GroupMemory, error) {
			jobs := *known.jobs
			var err error
			jobs.Held, err = groups.Held(group)
			return jobs, err
		}
	}
	if has.GroupMemory, err = whole(group); err == nil {
		jobs, jobsErr := part(group + "/" + jobsPart)
		if jobsErr == nil {
			has.jobs = &jobs
		}
		if err = jobsErr; err == nil || errors.Is(err, fs.ErrNotExist) {
			return has, true, nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		if _, gone := groups.Children(group); errors.Is(gone, fs.ErrNotExist) {
			return held{}, false, nil
		}
		err = fmt.Errorf("the kernel counts no memory for %s: %w", name, err)
	}
	return held{}, false, err
}

func limits(memory, swap uint64) []servicemanager.Property {
	return []servicemanager.Property{
		servicemanager.NumberProperty("MemoryMax", memory), servicemanager.NumberProperty("MemorySwapMax", swap),
	}
}

// Lift takes the limit off every chat scope of the install at home; there is nothing to lift where no user
// manager runs.
func Lift(ctx context.Context, runner servicemanager.Runner, groups gather.Cgroups, uid int, home string) error {
	if _, err := groups.Children(sliceGroup(uid)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	found, err := listScopes(groups, uid, nil)
	if found == nil {
		return err
	}
	table, tableErr := readTable(groups, uid)
	if table == nil {
		return errors.Join(err, tableErr)
	}
	install := gather.InstallAt(home)
	owned := table.ownScopes(install, found, table.inside(uid), func(string) bool { return false })
	return errors.Join(err, tableErr, owned, liftAll(ctx, runner, groups, uid, found),
		unweighSlice(ctx, runner, groups, uid))
}

// ownScopes drops from found every scope that is not install's: one is while a process of the install, or
// one without a mark at its home, runs in it, or once known says so, and never while its host is another install's.
func (table *table) ownScopes(
	install gather.Install, found map[string]held, inside map[string][]*process,
	known func(name string) bool,
) error {
	var faults []error
	for name := range found {
		if known(name) {
			continue
		}
		owned := false
		for _, one := range inside[name] {
			environment, err := table.environ(one)
			if err != nil {
				faults = append(faults, fmt.Errorf("whose %s is: %w", name, err))
			}
			if environment == nil {
				continue
			}
			mine := paths.InstallMarkOf(environment) == install.Mark
			if !mine {
				if mine, _, err = table.owned(install, one); err != nil {
					faults = append(faults, fmt.Errorf("whose %s is: %w", name, err))
				}
			}
			// The host is named in the scope's own name; its mark outweighs that of anything started in it.
			host := (&chat{host: one}).scope() == name
			if host && environment[paths.EnvInstallMark] != "" {
				owned = mine
				break
			}
			owned = owned || mine
		}
		if !owned {
			delete(found, name)
		}
	}
	return errors.Join(faults...)
}

// liftAll takes the limits off every scope in found and its jobs.
func liftAll(
	ctx context.Context, runner servicemanager.Runner, groups gather.Cgroups, uid int, found map[string]held,
) error {
	var faults []error
	for name, has := range found {
		faults = append(faults,
			limitScope(ctx, runner, groups, uid, name, has, gather.NoLimit, gather.NoLimit, gather.NoLimit))
	}
	return errors.Join(faults...)
}

// lift is a pass with the limit off: what the kernel killed is still named and told, the jobs' marks go,
// and what chats left behind in the scopes there are is ended.
func (keeper *Keeper) lift(ctx context.Context, table *table, found map[string]held, inside map[string][]*process) {
	chats, err := table.chats(keeper.Runtime)
	keeper.fault(err)
	keeper.last.chats = chats
	if keeper.Only != 0 {
		chats = only(chats, keeper.Only)
	}
	keeper.report(ctx, table, chats, found, 0)
	for name, has := range found {
		keeper.limitScope(ctx, name, has, gather.NoLimit, gather.NoLimit, gather.NoLimit)
	}
	for name := range found {
		for _, one := range inside[name] {
			keeper.unweigh(one)
		}
	}
	keeper.fault(unweighSlice(ctx, keeper.Runner, keeper.Groups, keeper.UID))
	if keeper.sweeping {
		keeper.endLeftovers(table, chats, found)
	}
	keeper.forget(table, found)
	clear(keeper.weighed)
	keeper.enforced, keeper.tight = false, false
}
