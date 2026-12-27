package chatmemory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"
)

// tellInterval is the least time between two messages to one chat.
const tellInterval = time.Minute

// job is one process as it was at the last look.
type job struct {
	processKey
	argv  []string
	bytes uint64
	rank  int64 // the kernel kills the highest first
}

// scope is what the passes remember of one chat's scope.
type scope struct {
	kills uint64 // told so far
	jobs  []job  // at the last look above half the limit
	owed  uint64 // kills not named yet
	asked bool   // they went unnamed for one pass already
	dead  losses // not told to the chat yet
	// sending is what the message on its way tells.
	sending losses
	last    time.Time
	busy    bool   // a message is on its way
	limit   uint64 // what the scope was last held to
}

// losses is what the kernel killed in one chat.
type losses struct {
	named   []job
	unnamed uint64
}

func (dead losses) none() bool { return len(dead.named) == 0 && dead.unnamed == 0 }

func (dead losses) with(more losses) losses {
	return losses{append(slices.Clone(dead.named), more.named...), dead.unnamed + more.unnamed}
}

// report names what the kernel killed in each scope since the pass before, logs it and tells the chat. A
// limit of 0 is one turned off: the kills name the one the scope was last held to.
func (keeper *Keeper) report(
	ctx context.Context, table *table, chats []*chat, found map[string]held, limit uint64,
) {
	living := map[string]*chat{}
	for _, chat := range chats {
		living[chat.scope()] = chat
	}
	for name, memory := range found {
		state := keeper.scopes[name]
		if state == nil {
			// Its kills so far were another Keeper's to tell.
			keeper.scopes[name] = &scope{kills: memory.Kills, limit: limit}
			continue
		}
		if limit != 0 {
			state.limit = limit
		}
		chat := living[name]
		keeper.lost(name, chat, state, state.killed(memory.Kills, table))
		if chat == nil { // a message would start the chat again
			state.dead = losses{}
			continue
		}
		if chat.engine == nil {
			continue // told once its engine is back
		}
		keeper.tell(ctx, name, chat)
	}
}

// lost logs what scope name lost and keeps it to be told to its chat.
func (keeper *Keeper) lost(name string, chat *chat, state *scope, dead losses) {
	if dead.none() {
		return
	}
	label := "that ended (" + name + ")"
	if chat != nil {
		label = chat.label()
	}
	keeper.warn("chat %s: %s", label, killNotice(dead, state.limit, keeper.Runtime.Config.Path))
	state.dead = state.dead.with(dead)
}

// remake is chat's scope made again: what the old one owed is named now, its processes being gone, and the
// kernel counts the new one's kills from 0.
func (keeper *Keeper) remake(table *table, chat *chat, limit uint64) {
	name := chat.scope()
	state := keeper.scopes[name]
	if state == nil {
		keeper.scopes[name] = &scope{limit: limit}
		return
	}
	dead := state.killed(state.kills, table)
	dead.unnamed += state.owed
	keeper.lost(name, chat, state, dead)
	state.kills, state.owed, state.asked, state.jobs, state.limit = 0, 0, false, nil, limit
}

// killed names the kills since the last look. The kernel counts a kill before the process is gone, so one
// that cannot be named waits for one more pass.
func (state *scope) killed(kills uint64, table *table) losses {
	if kills > state.kills {
		state.owed += kills - state.kills
	}
	state.kills = kills
	if state.owed == 0 {
		return losses{}
	}
	var dead losses
	var left []job
	var living uint64 // the most a living process above holds
	for _, one := range state.jobs {
		switch {
		case table.alive(one.processKey):
			living = max(living, one.bytes)
		case uint64(len(dead.named)) == state.owed:
		case one.bytes >= living/2:
			// The kernel took the highest in rank as it stood then, near the top of the last look. One far
			// below a living process ended by itself, while what was killed came and went between two looks.
			dead.named = append(dead.named, one)
			continue
		}
		left = append(left, one)
	}
	state.jobs = left
	state.owed -= uint64(len(dead.named))
	if state.owed > 0 && state.asked {
		dead.unnamed, state.owed = state.owed, 0
	}
	state.asked = state.owed > 0
	return dead
}

// remember keeps who holds how much in each scope above half the limit, for naming what is killed next.
func (keeper *Keeper) remember(
	inside map[string][]*process, found map[string]held, limit uint64,
) {
	keeper.tight = false
	for name, memory := range found {
		state := keeper.scopes[name]
		if state == nil || state.owed > 0 {
			continue
		}
		state.jobs = nil
		if memory.Held <= limit/2 {
			continue
		}
		keeper.tight = true
		for _, one := range inside[name] {
			score, err := keeper.Groups.OOMScoreAdj(one.pid)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					keeper.fault(fmt.Errorf("rank pid %d: %w", one.pid, err))
				}
				continue
			}
			state.jobs = append(state.jobs, job{
				one.processKey, one.argv, one.bytes, int64(one.bytes) + int64(score)*int64(limit/1000),
			})
		}
		slices.SortFunc(state.jobs, func(left, right job) int { return cmp.Compare(right.rank, left.rank) })
	}
}

// hostedScopes names the scope of every process there is, as if it hosted a chat: a scope none names lost its host.
func (table *table) hostedScopes() map[string]bool {
	hosted := map[string]bool{}
	for _, one := range table.ordered {
		hosted[(&chat{host: one}).scope()] = true
	}
	return hosted
}

// forget drops what is remembered of scopes and processes that are gone.
func (keeper *Keeper) forget(table *table, found map[string]held) {
	hosted := table.hostedScopes()
	for name, state := range keeper.scopes {
		if _, exists := found[name]; !exists && !hosted[name] && !state.busy {
			delete(keeper.scopes, name)
		}
	}
	for name := range keeper.origins {
		if !hosted[name] {
			delete(keeper.origins, name)
		}
	}
	for key := range keeper.weighed {
		if !table.alive(key) {
			delete(keeper.weighed, key)
		}
	}
}
