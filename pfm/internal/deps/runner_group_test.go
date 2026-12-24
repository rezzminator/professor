package deps

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// steppingClock is the fake clock moved by the sleeper itself, so a pause returns at once.
type steppingClock struct{ *clock.Fake }

func (c steppingClock) Sleep(_ context.Context, d time.Duration) error {
	c.Advance(d)
	return nil
}

// TestKillGroupUntilEmptyRepeatsWhileAMemberLives proves the group kill repeats for as long as a
// live member is listed, within its bound, and which failures end it.
func TestKillGroupUntilEmptyRepeatsWhileAMemberLives(t *testing.T) {
	testwait.ExactBounds(t)                        // the bound is the subject
	pgid := syscall.Getpgrp()                      // a live group, so an EPERM for it is a real refusal on both kernels
	pauses := int(groupKillBound / groupKillPause) // the pauses the bound holds
	unreadable := errors.New("process table unreadable")
	for _, row := range []struct {
		name      string
		kills     []error // each kill's answer in turn, nil past the end
		listed    int     // looks that list the members before the group reads empty
		listErr   error
		want      error
		wantText  string
		wantKills int
		wantLooks int
	}{
		{name: "gone at the first kill", kills: []error{syscall.ESRCH}, listed: 1, want: syscall.ESRCH, wantKills: 1},
		{name: "refused at the first kill", kills: []error{syscall.EPERM}, listed: 1, want: syscall.EPERM, wantKills: 1},
		{name: "empty at the first look", wantKills: 1, wantLooks: 1},
		{name: "a member outlives two kills", listed: 2, wantKills: 3, wantLooks: 3},
		{name: "unreadable table after the kill", listErr: unreadable, wantKills: 1, wantLooks: 1},
		{name: "gone at a repeat", kills: []error{nil, syscall.ESRCH}, listed: 1, wantKills: 2, wantLooks: 1},
		{name: "refused at a repeat", kills: []error{nil, syscall.EPERM}, listed: 5, want: syscall.EPERM, wantKills: 2, wantLooks: 1},
		{name: "empty at the bound", listed: pauses, wantKills: pauses + 1, wantLooks: pauses + 1},
		{
			name: "live past the bound", listed: pauses + 1, wantKills: pauses + 1, wantLooks: pauses + 1,
			wantText: "process group %d still has live members [7 8] 5s after SIGKILL",
		},
	} {
		kills, looks := 0, 0
		kill := func() error {
			kills++
			if kills <= len(row.kills) {
				return row.kills[kills-1]
			}
			return nil
		}
		live := func(group int) ([]int, error) {
			looks++
			if group != pgid {
				t.Errorf("%s: listed group %d, want %d", row.name, group, pgid)
			}
			if row.listErr != nil {
				return nil, row.listErr
			}
			if looks <= row.listed {
				return []int{7, 8}, nil
			}
			return nil, nil
		}
		err := killGroupUntilEmpty(steppingClock{clock.NewFake(time.Unix(0, 0))}, pgid, kill, live)
		switch {
		case row.wantText != "":
			if want := fmt.Sprintf(row.wantText, pgid); err == nil || err.Error() != want {
				t.Errorf("%s: error = %v, want %q", row.name, err, want)
			}
		case !errors.Is(err, row.want):
			t.Errorf("%s: error = %v, want %v", row.name, err, row.want)
		}
		if kills != row.wantKills || looks != row.wantLooks {
			t.Errorf("%s: kills, looks = %d, %d, want %d, %d", row.name, kills, looks, row.wantKills, row.wantLooks)
		}
	}
}
