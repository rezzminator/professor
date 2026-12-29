package chatmemory

import (
	"maps"
	"time"
)

// youth is when a process was first seen and when it is to be read next, zero once it was read its last time.
type youth struct{ since, due time.Time }

// read is the youth of a process read now.
func (one youth) read(now time.Time) youth {
	age := now.Sub(one.since)
	if age >= youngAge {
		return youth{one.since, time.Time{}}
	}
	return youth{one.since, one.since.Add(min(2*age, youngAge))}
}

// watchBirths drops from the young who is no longer and adds born.
func (look *look) watchBirths(born []int, now time.Time) {
	if look.young == nil {
		look.young = map[int]youth{}
	}
	for pid, one := range look.young {
		if one.due.IsZero() || now.Before(one.since) {
			delete(look.young, pid)
		}
	}
	look.watch(born, now)
}

func (look *look) watch(pids []int, now time.Time) {
	for _, pid := range pids {
		if _, known := look.young[pid]; !known {
			look.young[pid] = youth{now, now}
		}
	}
}

// sweptAll drops those past their youth: the sweep of now reads them with all else.
func (look *look) sweptAll(now time.Time) {
	maps.DeleteFunc(look.young, func(_ int, one youth) bool { return now.Sub(one.since) >= youngAge })
}
