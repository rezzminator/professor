package chatmemory

import (
	"fmt"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
)

func TestReadTableLeavesOutAndNames(t *testing.T) {
	host := newHost(t, 1,
		running{pid: 1, parent: 0, argv: "init", uid: 7},
		running{pid: 20, parent: 1, argv: "/lib/systemd/systemd --user"},
		running{pid: 21, parent: 20, argv: "service", megabytes: 2},
		running{pid: 22, parent: 21, argv: "child"},
		running{pid: 23, parent: 1, argv: "torn"},
		running{pid: 24, parent: 21, argv: "ended"},
		running{pid: 25, parent: 9, argv: "left"},
		running{pid: 26, parent: 27, argv: "outlived"},
		running{pid: 27, parent: 26, argv: "reused"},
		// Another user's supervisor is in no table and still a parent; a later holder of its pid is none.
		running{pid: 28, parent: 1, argv: "supervisor", uid: 7},
		running{pid: 29, parent: 28, argv: "supervised"},
		running{pid: 30, parent: 31, argv: "forsaken"},
		running{pid: 31, parent: 1, argv: "taker", uid: 7},
	)
	host.write("proc/23/cgroup", "4:memory:/old\n")
	host.write("proc/24/status", "Name:\tended\nState:\tZ (zombie)\nUid:\t1000\t1000\t1000\t1000\nThreads:\t1\n")
	table, err := readTable(host.groups, testUID)
	if err == nil || err.Error() != `read pid 23: pid 23: no cgroup v2 on this host: "4:memory:/old\n"` {
		t.Fatalf("err = %v, want pid 23 named", err)
	}
	var got []string
	for _, one := range table.ordered {
		got = append(
			got,
			fmt.Sprintf(
				"%d under %d orphan %t holds %d MB runs %d",
				one.pid,
				one.parent,
				table.orphan(one),
				one.bytes>>20,
				len(one.below),
			),
		)
	}
	want := []string{
		"20 under 1 orphan true holds 0 MB runs 1", "21 under 20 orphan true holds 2 MB runs 1",
		"22 under 21 orphan false holds 0 MB runs 0", "25 under 9 orphan true holds 0 MB runs 0",
		// 27 got the pid of 26's parent after 26 began: a later process is no parent, and no cycle closes.
		"26 under 0 orphan true holds 0 MB runs 1", "27 under 26 orphan false holds 0 MB runs 0",
		"29 under 28 orphan false holds 0 MB runs 0", "30 under 31 orphan true holds 0 MB runs 0",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("table = %q\nwant    %q", got, want)
	}
	if !table.alive(processKey{21, 210}) || table.alive(processKey{21, 211}) || table.alive(processKey{24, 240}) {
		t.Fatal("alive tells a process by its pid alone, or a zombie as alive")
	}
}

// reusedPID answers with a later process's start time from its second look on.
type reusedPID struct {
	gather.ProcFS
	looks *int
}

func (procs reusedPID) Stat(pid int) (gather.ProcStat, error) {
	stat, err := procs.ProcFS.Stat(pid)
	*procs.looks++
	if *procs.looks > 1 {
		stat.StartTime++
	}
	return stat, err
}

func TestAPidThatChangedHandsIsNobody(t *testing.T) {
	host := newHost(t, 1, running{pid: 30, parent: 1, argv: "job"})
	procs, err := gather.OpenProcFS(host.groups.Proc)
	if err != nil {
		t.Fatal(err)
	}
	if one, err := readProcess(host.groups, reusedPID{procs, new(int)}, 30, testUID); one != nil || err != nil {
		t.Fatalf("readProcess over a reused pid = %+v, %v, want nobody", one, err)
	}
	held := &table{procs: reusedPID{procs, new(int)}}
	old := &process{processKey: processKey{30, 299}}
	if environment, err := held.environ(old); environment != nil || err != nil {
		t.Fatalf("environ of a reused pid = %q, %v, want none", environment, err)
	}
}
