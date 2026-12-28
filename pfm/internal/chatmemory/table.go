package chatmemory

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

// processKey is one process, never a later one given the same pid.
type processKey struct {
	pid   int
	start uint64
}

type process struct {
	processKey
	parent  int
	command string // the kernel's short name
	argv    []string
	group   string // the control group it runs in
	bytes   uint64
	below   []*process
	// stranger marks another user's process: of it only its parent is known.
	stranger bool
}

func (one *process) program() string {
	if len(one.argv) == 0 {
		return ""
	}
	return filepath.Base(one.argv[0])
}

// tree is one and everything under it, but for what skip names and all under that.
func (one *process) tree(skip func(*process) bool) []*process {
	found := []*process{one}
	for index := 0; index < len(found); index++ {
		for _, child := range found[index].below {
			if !skip(child) {
				found = append(found, child)
			}
		}
	}
	return found
}

// table is every living process of one user.
type table struct {
	procs     gather.ProcFS
	processes map[int]*process
	ordered   []*process // by pid
	// What chats finds: the carriers, which several chats share, and the roots no chat's tree reaches into.
	carriers []*process
	apart    map[*process]bool
	// strangers are the pids with another user's process right below them.
	strangers map[int]bool
	own       func(executable string) bool // tells the pfm and the crosschat of the install whose chats these are
}

// readTable reads uid's processes. One that cannot be read is left out and named in the error; a table that
// cannot be read at all is nil.
func readTable(groups gather.Cgroups, uid int) (*table, error) {
	procs, err := gather.OpenProcFS(groups.Proc)
	if err != nil {
		return nil, err
	}
	pids, err := procs.PIDs()
	if err != nil {
		return nil, err
	}
	table := &table{procs: procs, processes: map[int]*process{}, strangers: map[int]bool{}}
	var faults []error
	for _, pid := range pids {
		one, err := readProcess(groups, procs, pid, uid)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			faults = append(faults, fmt.Errorf("read pid %d: %w", pid, err))
		}
		if err == nil && one != nil && one.stranger {
			table.strangers[one.parent] = true
			continue
		}
		if err == nil && one != nil {
			table.processes[pid] = one
			table.ordered = append(table.ordered, one)
		}
	}
	for _, one := range table.ordered {
		parent := table.processes[one.parent]
		switch {
		case parent == nil:
		case parent.start > one.start:
			// A later process was given the pid of the parent that ended; linked, it could close a cycle.
			one.parent = 0
		default:
			parent.below = append(parent.below, one)
		}
	}
	return table, errors.Join(faults...)
}

// readProcess is nil for a process that ended, the pid's next holder included, and a stranger for another user's.
func readProcess(groups gather.Cgroups, procs gather.ProcFS, pid, uid int) (*process, error) {
	stat, err := procs.Stat(pid)
	if err != nil {
		return nil, err
	}
	status, err := groups.Status(pid)
	if err != nil || status.Zombie {
		return nil, err
	}
	if int(status.EffectiveUID) != uid {
		return &process{processKey: processKey{pid, stat.StartTime}, parent: stat.ParentPID, stranger: true}, nil
	}
	argv, err := procs.Cmdline(pid)
	if err != nil {
		return nil, err
	}
	group, err := groups.GroupOf(pid)
	if err != nil {
		return nil, err
	}
	// What was read in between is another process's where the pid changed hands.
	if now, err := procs.Stat(pid); err != nil || now.StartTime != stat.StartTime {
		return nil, err
	}
	return &process{
		processKey: processKey{pid, stat.StartTime}, parent: stat.ParentPID, command: status.Command,
		argv: argv, group: group, bytes: status.Bytes,
	}, nil
}

func (table *table) alive(key processKey) bool {
	one := table.processes[key.pid]
	return one != nil && one.processKey == key
}

// inside is the processes of each unit of the user manager.
func (table *table) inside(uid int) map[string][]*process {
	units := map[string][]*process{}
	for _, one := range table.ordered {
		if unit := unitOf(one.group, uid); unit != "" {
			units[unit] = append(units[unit], one)
		}
	}
	return units
}

// foreign reports a process under another chat's host or a carrier, wherever it runs.
func (table *table) foreign(one *process, chat *chat) bool {
	for above := one; above != nil && above != chat.host; above = table.processes[above.parent] {
		if table.apart[above] || slices.Contains(table.carriers, above) {
			return true
		}
	}
	return false
}

// still reports whether one's pid is still its own: what was read by pid just before is then one's.
func (table *table) still(one *process) (bool, error) {
	now, err := table.procs.Stat(one.pid)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && now.StartTime == one.start, err
}

// environ is one's environment, nil for a process that ended or whose environment the kernel withholds.
func (table *table) environ(one *process) (map[string]string, error) {
	environment, err := table.procs.Environ(one.pid)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, gather.ErrForeignProcess) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if same, err := table.still(one); !same {
		return nil, err
	}
	return environment, nil
}

// orphan is a process whose parent is gone: none, or whoever takes in the orphans of the host.
func (table *table) orphan(one *process) bool {
	if parent := table.processes[one.parent]; parent != nil {
		return parent.pid == 1 || parent.program() == "systemd" && slices.Contains(parent.argv, "--user")
	}
	if one.parent <= 1 {
		return true
	}
	// Another user's process is in no table: it is gone only once the kernel says so, or a later one has its pid.
	stat, err := table.procs.Stat(one.parent)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	return stat.StartTime > one.start
}
