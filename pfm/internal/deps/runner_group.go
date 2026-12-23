package deps

import (
	"context"
	"fmt"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

const (
	groupKillPause = 5 * time.Millisecond
	groupKillBound = 5 * time.Second
)

// signalGroup sends sig to process group pgid, a SIGKILL through killGroup.
func signalGroup(pgid int, sig syscall.Signal) error {
	if sig == syscall.SIGKILL {
		return killGroup(pgid)
	}
	return sendGroupSignal(pgid, sig)
}

// killGroupUntilEmpty runs kill, a SIGKILL to process group pgid, and repeats it for as long as live
// lists a member, for a kernel whose one group signal can miss a child still being forked. The first
// kill's failure is returned as it is; after a kill that landed, a group that reads gone or a process
// table that cannot be read ends it without error.
func killGroupUntilEmpty(c clock.Clock, pgid int, kill func() error, live func(int) ([]int, error)) error {
	if err := kill(); err != nil {
		return err
	}
	deadline := c.Now().Add(clock.Bound(groupKillBound))
	for {
		members, err := live(pgid)
		if err != nil || len(members) == 0 {
			return nil
		}
		if !c.Now().Before(deadline) {
			return fmt.Errorf(
				"process group %d still has live members %v %s after SIGKILL", pgid, members, groupKillBound,
			)
		}
		// Not the caller's context: a cancelled one is why the group is being killed.
		if err := c.Sleep(context.Background(), groupKillPause); err != nil {
			return fmt.Errorf("wait to kill process group %d again: %w", pgid, err)
		}
		if err := kill(); err != nil {
			if GroupGone(pgid, err) {
				return nil
			}
			return err
		}
	}
}
