package deps

import (
	"errors"
	"fmt"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

// darwinZombie is SZOMB and darwinExiting P_WEXIT in Darwin's sys/proc.h: a process that has exited
// and waits to be reaped, and one still exiting.
const (
	darwinZombie  = 5
	darwinExiting = 0x00002000
)

// GroupGone reports whether err, a signal to process group pgid refused, means the group holds
// nothing left to signal. Darwin answers ESRCH for a reaped group and EPERM, not success, for a group
// whose every member has exited or is exiting (P_WEXIT, as gather counts it dead) and waits unreaped;
// EPERM with a live member is a real refusal, so
// the process table decides, and a table that cannot be read leaves the refusal standing.
func GroupGone(pgid int, err error) bool {
	if errors.Is(err, syscall.ESRCH) {
		return true
	}
	if !errors.Is(err, syscall.EPERM) {
		return false
	}
	members, listErr := liveGroupMembers(pgid)
	return listErr == nil && len(members) == 0
}

// killGroup SIGKILLs the whole process group pgid. Darwin signals the members it lists, so a child
// whose fork is in flight joins afterwards and is missed: the kill repeats until none is left.
func killGroup(pgid int) error {
	kill := func() error { return sendGroupSignal(pgid, syscall.SIGKILL) }
	return killGroupUntilEmpty(clock.Real, pgid, kill, liveGroupMembers)
}

// liveGroupMembers lists the pids of group pgid that are neither zombie nor exiting.
func liveGroupMembers(pgid int) ([]int, error) {
	members, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", pgid)
	if err != nil {
		return nil, fmt.Errorf("list process group %d: %w", pgid, err)
	}
	var live []int
	for i := range members {
		if members[i].Proc.P_stat != darwinZombie && members[i].Proc.P_flag&darwinExiting == 0 {
			live = append(live, int(members[i].Proc.P_pid))
		}
	}
	return live, nil
}
