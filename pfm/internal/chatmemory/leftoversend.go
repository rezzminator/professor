package chatmemory

import (
	"fmt"
	"slices"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// termGrace is what a process gets to leave on SIGTERM.
const termGrace = 10 * time.Second

// end sends each process of tree the signal it is due. The tree is judged once more on a new look at all processes
// first: a chat may have come to run in it.
func (keeper *Keeper) end(tree *leftTree, rule endingRule, now time.Time) error {
	if keeper.Preview {
		for _, one := range tree.members {
			keeper.log("would end %s: %s", keeper.describe(tree, one), rule.reason)
		}
		return nil
	}
	if !slices.ContainsFunc(tree.members, func(one *process) bool { return keeper.due(one, now) != 0 }) {
		return nil
	}
	fresh, err := readTable(keeper.Groups, keeper.UID)
	if err != nil {
		return err // told by the next pass too; what could not be read may be a chat's
	}
	fresh.own = ownPrograms(keeper.Runtime.Paths.Home, keeper.Env)
	chats, err := fresh.chats(keeper.Runtime)
	if err != nil {
		return err
	}
	root := fresh.processes[tree.root.pid]
	if root == nil || root.processKey != tree.root.processKey || !fresh.orphan(root) {
		return nil
	}
	scope := tree.scope
	if tree, err = keeper.leftBehind(fresh, chats, root); err != nil || tree == nil || tree.scope != scope {
		return err
	}
	again := keeper.rule(tree, now)
	if again == nil {
		return nil
	}
	deleted := keeper.leftovers[root.processKey].deleted
	for _, one := range tree.members {
		signal := keeper.due(one, now)
		if signal == 0 {
			continue
		}
		// Read while it lives.
		said := keeper.describe(tree, one)
		sent, err := keeper.signal(fresh, tree, one, *again, signal)
		if err != nil {
			return fmt.Errorf("end %s: %w", said, err)
		}
		if sent == gather.OutcomeGone {
			continue
		}
		if sent != gather.OutcomeSent {
			return nil // the rule holds no longer for the whole tree
		}
		known := keeper.leftovers[one.processKey]
		if known.termed.IsZero() {
			// What its parent's end leaves an orphan goes on with the same count.
			known = leftover{scope: scope, deleted: deleted, termed: keeper.Clock.Now()}
		} else {
			known.killed = true
		}
		keeper.leftovers[one.processKey] = known
		keeper.warn("sent %s to %s: %s", signalNames[signal], said, again.reason)
	}
	return nil
}

var signalNames = map[syscall.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGKILL: "SIGKILL"}

// due is the signal one gets next, 0 while it has one to answer.
func (keeper *Keeper) due(one *process, now time.Time) syscall.Signal {
	known := keeper.leftovers[one.processKey]
	switch {
	case known.termed.IsZero():
		return syscall.SIGTERM
	case !known.killed && now.Sub(known.termed) >= termGrace:
		return syscall.SIGKILL
	}
	return 0
}

// signal sends one its signal if it is still the process that was judged, still among the scope's jobs, and rule
// still holds for its folder.
func (keeper *Keeper) signal(
	table *table, tree *leftTree, one *process, rule endingRule, signal syscall.Signal,
) (gather.Outcome, error) {
	identity, err := gather.IdentifyProcess(keeper.Door.Procs, one.pid)
	if gather.IsGone(err) || err == nil && identity.Start != one.start {
		return gather.OutcomeGone, nil
	}
	if err != nil {
		return 0, err
	}
	sent, err := keeper.Door.Signal(gather.Target{Identity: identity, Check: func(gather.Identity) (bool, error) {
		group, err := keeper.Groups.GroupOf(one.pid)
		if err != nil {
			return false, err
		}
		folder, err := table.procs.(gather.ProcWorkingDirectory).WorkingDirectory(one.pid)
		return err == nil && partHolding(group, tree.scope) == jobsPart && rule.holds(folder), err
	}}, signal)
	if gather.IsGone(err) {
		return gather.OutcomeGone, nil
	}
	return sent, err
}

// describe says what one is. Its command line may hold a secret, and a program can write its whole command line
// over its first word, so it is named by the kernel's short name.
func (keeper *Keeper) describe(tree *leftTree, one *process) string {
	age := "an unknown time"
	if births, ok := keeper.procs().(gather.ProcBirth); ok {
		if born, err := births.Birth(one.pid); err == nil {
			age = keeper.Clock.Now().Sub(time.Unix(born, 0)).Truncate(time.Second).String()
		}
	}
	folder := tree.folders[one]
	state := ""
	if folder.Deleted {
		state = ", deleted"
	}
	return fmt.Sprintf("pid %d (%q, running for %s in %q%s), left behind by chat %s",
		one.pid, one.command, age, folder.Path, state, keeper.leaver(tree))
}

// leaver names the chat tree is of.
func (keeper *Keeper) leaver(tree *leftTree) string {
	if tree.chat != nil {
		return tree.chat.label()
	}
	// Only a name for the log: without the environment the scope still tells which chat it was.
	if environment, err := keeper.procs().
		Environ(tree.root.pid); err == nil &&
		environment[paths.EnvCrosschatChat] != "" {
		return environment[paths.EnvCrosschatChat] + " (" + tree.scope + ")"
	}
	return "of " + tree.scope
}

func (keeper *Keeper) procs() gather.ProcFS { return gather.RealProcFS{Root: keeper.Groups.Proc} }
