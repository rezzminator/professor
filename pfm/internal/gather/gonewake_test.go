package gather

import (
	"io/fs"
	"testing"
)

// watchedProcess is one process as two reads in a row find it.
type watchedProcess struct {
	t      *testing.T
	pid    int
	stats  []ProcStat
	errs   []error
	zombie []bool
	reads  int
}

func (proc *watchedProcess) Stat(pid int) (ProcStat, error) {
	if pid != proc.pid {
		proc.t.Fatalf("read pid %d, want %d", pid, proc.pid)
	}
	proc.reads++
	return proc.stats[proc.reads-1], proc.errs[proc.reads-1]
}

func (proc *watchedProcess) ProcessIdentity(int) (ProcessIdentity, error) {
	return ProcessIdentity{Zombie: proc.zombie[proc.reads-1]}, nil
}

// TestGoneWakeFollowsTheOneProcessItWasGiven: it wakes for the end of that
// process alone, and what it cannot read never reads as an end.
func TestGoneWakeFollowsTheOneProcessItWasGiven(t *testing.T) {
	same, other := []ProcStat{{StartTime: 7}, {StartTime: 7}}, []ProcStat{{StartTime: 7}, {StartTime: 8}}
	for _, row := range []struct {
		name         string
		pid          int
		stats        []ProcStat
		errs         [2]error
		zombie       [2]bool
		noWake, want bool
	}{
		{name: "still running", pid: 40, stats: same},
		{name: "ended", pid: 40, stats: same, errs: [2]error{nil, fs.ErrNotExist}, want: true},
		{name: "ended, not yet reaped", pid: 40, stats: same, zombie: [2]bool{false, true}, want: true},
		{name: "pid reused", pid: 40, stats: other, want: true},
		{name: "unreadable later", pid: 40, stats: same, errs: [2]error{nil, fs.ErrPermission}},
		{name: "ended before the watch", pid: 40, stats: same, errs: [2]error{fs.ErrNotExist, fs.ErrNotExist}, want: true},
		{name: "unreaped before the watch", pid: 40, stats: same, zombie: [2]bool{true, true}, want: true},
		{name: "unreadable from the start", pid: 40, stats: same, errs: [2]error{fs.ErrPermission, nil}, noWake: true},
		{name: "no process", stats: same, noWake: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			wake := GoneWake(&watchedProcess{
				t: t, pid: row.pid, stats: row.stats, errs: row.errs[:], zombie: row.zombie[:],
			}, row.pid)
			if (wake == nil) != row.noWake {
				t.Fatalf("no wake = %v, want %v", wake == nil, row.noWake)
			}
			if wake != nil && wake() != row.want {
				t.Fatalf("wake = %v, want %v", !row.want, row.want)
			}
		})
	}
}
