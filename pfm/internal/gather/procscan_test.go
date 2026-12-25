package gather

import (
	"errors"
	"io/fs"
	"reflect"
	"slices"
	"testing"
)

// unlistedProcFS lists a pid that exited before its argv was read.
type unlistedProcFS struct{ *fakeProcFS }

func (proc unlistedProcFS) PIDs() ([]int, error) {
	pids, err := proc.fakeProcFS.PIDs()
	return slices.Insert(pids, len(pids)/2, 9999), err
}

type unreadableTable struct{ *fakeProcFS }

func (unreadableTable) PIDs() ([]int, error) { return nil, fs.ErrPermission }

// Every process is read under its own pid, one that exited is absent, and a
// table that cannot be listed is an error, never an empty machine.
func TestProcessCmdlines(t *testing.T) {
	processes := map[int]fakeProcess{}
	want := map[int][]string{}
	for pid := 1; pid <= 500; pid++ {
		argv := []string{"process", string(rune('a' + pid%26)), string(rune(0x4e00 + pid))}
		processes[pid], want[pid] = fakeProcess{cmdline: argv}, argv
	}
	// A kernel thread has no argv and is still a process.
	processes[501], want[501] = fakeProcess{}, []string(nil)
	proc := &fakeProcFS{processes: processes}
	if got, err := processCmdlines(unlistedProcFS{proc}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"processCmdlines = %d processes, %v; want the %d readable ones, each its own argv",
			len(got),
			err,
			len(want),
		)
	}
	if got, err := processCmdlines(&fakeProcFS{}); err != nil || len(got) != 0 {
		t.Fatalf("an empty table = %v, %v; want no process", got, err)
	}
	if got, err := processCmdlines(unreadableTable{proc}); got != nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("an unreadable table = %v, %v; want %v", got, err, fs.ErrPermission)
	}
}
