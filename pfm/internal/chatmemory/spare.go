package chatmemory

import (
	"errors"
	"fmt"
	"io/fs"
)

// What the kernel adds to a process's share of the memory when the scope as a whole is full: a chat's jobs die
// before its own pfm and crosschat programs, these before its engine, however little each holds.
const (
	jobScore    = 500
	helperScore = 250
)

// weigh gives every process of chat's scope but its host and engine its score, once for each program it runs: one
// that sets its own later keeps it. A mark the host and engine inherited is undone.
func (keeper *Keeper) weigh(table *table, chat *chat, inside []*process) {
	host, read := 0, false // the host's score, read when the first new process needs it
	for _, one := range inside {
		if table.foreign(one, chat) {
			continue
		}
		_, due := table.partOf(chat, one)
		if due == 0 {
			keeper.unweigh(one)
			continue
		}
		if keeper.weighed[one.processKey] == due {
			continue
		}
		score, err := keeper.Groups.OOMScoreAdj(one.pid)
		if err == nil && !read {
			host, err = keeper.Groups.OOMScoreAdj(chat.host.pid)
			read = err == nil
		}
		// Any other score is the program's own choice.
		inherited := score == 0 || score == helperScore || score == jobScore || score == host && score < due
		if err == nil && inherited && score != due {
			err = keeper.score(one, due)
		}
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				keeper.fault(fmt.Errorf("give pid %d its kill score: %w", one.pid, err))
			}
			continue
		}
		keeper.weighed[one.processKey] = due
	}
}

// unweigh spares one that was just read or has a score from here: any other was spared when it was read.
func (keeper *Keeper) unweigh(one *process) {
	if _, given := keeper.weighed[one.processKey]; given || one.fresh {
		delete(keeper.weighed, one.processKey)
		keeper.fault(keeper.spare(one))
	}
}

// spare undoes such a score: a chat started from another chat's job is born with it.
func (keeper *Keeper) spare(one *process) error {
	score, err := keeper.Groups.OOMScoreAdj(one.pid)
	if err == nil && (score == jobScore || score == helperScore) {
		// Root may have set a floor under the score, as systemd does for a service.
		for _, lower := range []int{0, 100, 200} {
			if err = keeper.score(one, lower); !errors.Is(err, fs.ErrPermission) {
				break
			}
		}
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("take the kill score off pid %d: %w", one.pid, err)
}

func (keeper *Keeper) score(one *process, value int) error {
	if keeper.gone(one) {
		return nil // its pid may be another's by now
	}
	if keeper.Preview {
		keeper.log("would set the kill score of pid %d (%s) to %d", one.pid, one.program(), value)
		return nil
	}
	return keeper.Groups.SetOOMScoreAdj(one.pid, value)
}
