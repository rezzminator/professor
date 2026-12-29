package chatmemory

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	// deletedAge is how long a tree nobody owns works in deleted folders before it is ended.
	deletedAge = 10 * time.Minute
	// endedAge is how long a chat has been over before what it left in a temporary folder is ended: long enough
	// for a run to outlive a reload or a restart of its chat.
	endedAge = 24 * time.Hour
)

// leftover is what the passes remember of a job nobody owns.
type leftover struct {
	scope   string
	deleted time.Time // since when all its tree is seen in deleted folders, zero while it is not
	termed  time.Time // when SIGTERM was sent to it, zero before
	killed  bool      // SIGKILL was sent: only the kernel can keep it now
}

// leftTree is an ownerless job and all below it. It is judged as one: a rule holds for it when it holds for each of
// its processes, since one that works elsewhere may be what somebody left running on purpose.
type leftTree struct {
	root    *process
	members []*process // parents first, so that no parent starts a child again
	scope   string
	chat    *chat // the living chat it is of, nil for an ended one's
	folders map[*process]gather.WorkingDirectory
	deleted bool // all work in deleted folders
	scratch bool // all work in temporary folders
}

// endingRule is why a tree is ended.
type endingRule struct {
	reason string
	holds  func(gather.WorkingDirectory) bool // still true of one process
}

// endLeftovers ends the jobs in the scopes of found that nobody owns any more and that are provably of no use: all
// that work in a deleted folder, and in a temporary one those of a chat long over. Whatever else an ended chat
// left stays, for it may run on purpose.
func (keeper *Keeper) endLeftovers(table *table, chats []*chat, found map[string]held) {
	now, hosted := keeper.Clock.Now(), table.hostedScopes()
	for name := range found {
		if hosted[name] {
			delete(keeper.ended, name)
		} else if since, known := keeper.ended[name]; !known || since.After(now) {
			keeper.ended[name] = now
		}
	}
	maps.DeleteFunc(keeper.ended, func(name string, _ time.Time) bool { _, exists := found[name]; return !exists })
	// What a tree judged now does not hold has an owner again or is gone: its counts start anew.
	unseen := maps.Clone(keeper.leftovers)
	for _, one := range table.ordered {
		name := unitOf(one.group, keeper.UID)
		if _, exists := found[name]; !exists || !table.orphan(one) {
			continue
		}
		tree, err := keeper.leftBehind(table, chats, one)
		keeper.fault(err)
		keeper.watch(one, name, tree, now)
		if tree == nil {
			continue
		}
		for _, member := range tree.members {
			delete(unseen, member.processKey)
		}
		if rule := keeper.rule(tree, now); rule != nil {
			keeper.fault(keeper.end(tree, *rule, now))
		}
	}
	for key := range unseen {
		delete(keeper.leftovers, key)
	}
	keeper.last.wake = keeper.nextDue(now)
}

// nextDue is when the next of the counts kept here runs out, zero for none that has not yet.
func (keeper *Keeper) nextDue(now time.Time) (next time.Time) {
	soonest := func(due time.Time) {
		if due.After(now) && (next.IsZero() || due.Before(next)) {
			next = due
		}
	}
	for _, known := range keeper.leftovers {
		switch {
		case !known.termed.IsZero():
			soonest(known.termed.Add(termGrace))
		case !known.deleted.IsZero():
			soonest(known.deleted.Add(deletedAge))
		}
	}
	for _, since := range keeper.ended {
		soonest(since.Add(endedAge))
	}
	return next
}

// watch keeps since when root's tree is seen in deleted folders; a look that does not show it there, a failed one
// too, starts the count anew.
func (keeper *Keeper) watch(root *process, scope string, tree *leftTree, now time.Time) {
	if tree == nil {
		delete(keeper.leftovers, root.processKey)
		return
	}
	known := keeper.leftovers[root.processKey]
	if known.scope != scope { // another scope's: a pid and start time met again after a reboot, or adopted
		known = leftover{scope: scope}
	}
	if !tree.deleted {
		known.deleted = time.Time{}
	} else if known.deleted.IsZero() || known.deleted.After(now) {
		known.deleted = now
	}
	keeper.leftovers[root.processKey] = known
}

// rule is the one that ends tree now, nil for none.
func (keeper *Keeper) rule(tree *leftTree, now time.Time) *endingRule {
	since := keeper.leftovers[tree.root.processKey].deleted
	if tree.deleted && !since.IsZero() && now.Sub(since) >= deletedAge {
		return &endingRule{
			fmt.Sprintf("nobody owns it and its working folder has been deleted for %s or more", deletedAge),
			func(folder gather.WorkingDirectory) bool { return folder.Deleted },
		}
	}
	over, known := keeper.ended[tree.scope]
	if tree.scratch && known && tree.chat == nil && now.Sub(over) >= endedAge {
		return &endingRule{
			fmt.Sprintf("nobody owns it, its chat ended %s or more ago and it works in a temporary folder", endedAge),
			func(folder gather.WorkingDirectory) bool { return keeper.temporary(folder.Path) },
		}
	}
	return nil
}

// temporary reports a folder that is or lies in a temporary directory of this machine.
func (keeper *Keeper) temporary(folder string) bool {
	return slices.ContainsFunc(paths.TempRootsFrom(keeper.Env), func(root string) bool {
		return folder == root || strings.HasPrefix(folder, root+"/")
	})
}

// leftBehind is the tree under root, an ownerless process, nil for one that may not be ended: a process of it is
// no job of the scope, cannot be told, or is one that is never ended.
func (keeper *Keeper) leftBehind(table *table, chats []*chat, root *process) (*leftTree, error) {
	directories, ok := table.procs.(gather.ProcWorkingDirectory)
	if !ok {
		return nil, errors.New("the process table tells no working folders")
	}
	tree := &leftTree{
		root: root, scope: unitOf(root.group, keeper.UID),
		folders: map[*process]gather.WorkingDirectory{}, deleted: true, scratch: true,
	}
	for _, one := range root.tree(func(*process) bool { return false }) {
		folder, err := directories.WorkingDirectory(one.pid)
		if err != nil {
			if same, stillErr := table.still(one); stillErr == nil && !same && one != root {
				continue // ended since the look
			}
			return nil, unknownFolder(err)
		}
		tree.members, tree.folders[one] = append(tree.members, one), folder
		tree.deleted, tree.scratch = tree.deleted && folder.Deleted, tree.scratch && keeper.temporary(folder.Path)
	}
	engineOf := engineMatcher(keeper.Runtime.Config)
	for _, one := range tree.members {
		if unitOf(one.group, keeper.UID) != tree.scope || partHolding(one.group, tree.scope) != jobsPart ||
			table.strangers[one.pid] {
			return nil, nil
		}
		if kept, err := table.neverEnded(one, engineOf); err != nil || kept {
			return nil, err
		}
	}
	for _, chat := range chats {
		if slices.Contains(chat.members, root) || tree.chat == nil && chat.scope() == tree.scope {
			tree.chat = chat
		}
	}
	return tree, nil
}

// unknownFolder is the fault of a folder that could not be read. One the kernel withholds, or of a process that
// just ended, is none to tell of.
func unknownFolder(err error) error {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// neverEnded reports a chat's host or engine, a terminal server, and this install's own programs. One whose
// program file cannot be read may be any of them.
func (table *table) neverEnded(one *process, engineOf func([]string) pfmengine.ID) (bool, error) {
	if _, hosts := table.chatHost(one, engineOf); hosts || engineOf(one.argv) != "" || isHerdrServer(one) ||
		one.command == "tmux: server" {
		return true, nil
	}
	executables, ok := table.procs.(gather.ProcExecutable)
	if !ok {
		return true, errors.New("the process table tells no program files")
	}
	executable, err := executables.Executable(one.pid)
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return err != nil || table.own(executable), err
}
