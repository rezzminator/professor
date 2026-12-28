package chatmemory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// What a restart or an update must not lose: the kills already counted and those no chat was told of yet.

type savedJob struct {
	PID   int      `json:"pid"`
	Start uint64   `json:"start"`
	Argv  []string `json:"argv"`
	Bytes uint64   `json:"bytes"`
}

type savedScope struct {
	Kills   uint64     `json:"kills"`
	Named   []savedJob `json:"named,omitempty"`
	Unnamed uint64     `json:"unnamed,omitempty"`
	Told    time.Time  `json:"told"`
	Limit   uint64     `json:"limit,omitempty"`
}

func statePath(values paths.Values) string {
	return filepath.Join(filepath.Dir(values.StateDB), "chat-memory.json")
}

// load takes over what the Keeper before this one left.
func (keeper *Keeper) load() error {
	if keeper.State == "" {
		return nil
	}
	content, err := os.ReadFile(keeper.State)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	var saved map[string]savedScope
	if err == nil {
		err = json.Unmarshal(content, &saved)
	}
	if err != nil {
		return fmt.Errorf("read the kills left untold in %s: %w", keeper.State, err)
	}
	for name, one := range saved {
		state := &scope{kills: one.Kills, last: one.Told, limit: one.Limit, dead: losses{unnamed: one.Unnamed}}
		for _, named := range one.Named {
			state.dead.named = append(state.dead.named, job{
				processKey: processKey{named.PID, named.Start}, argv: named.Argv, bytes: named.Bytes,
			})
		}
		keeper.scopes[name] = state
	}
	keeper.saved = content
	return nil
}

// save writes State when it changed. A message still on its way counts as untold.
func (keeper *Keeper) save() error {
	if keeper.State == "" {
		return nil
	}
	saved := map[string]savedScope{}
	for name, state := range keeper.scopes {
		dead := state.sending.with(state.dead)
		one := savedScope{
			Kills: state.kills - state.owed, Unnamed: dead.unnamed, Told: state.last, Limit: state.limit,
		}
		for _, named := range dead.named {
			one.Named = append(one.Named, savedJob{named.pid, named.start, named.argv, named.bytes})
		}
		saved[name] = one
	}
	content, err := json.Marshal(saved)
	if err == nil && !bytes.Equal(content, keeper.saved) {
		if err = os.MkdirAll(filepath.Dir(keeper.State), 0o755); err == nil {
			// The command lines of a chat's programs may hold secrets.
			err = atomicfile.Write(keeper.State, content, 0o600)
		}
		if err == nil {
			keeper.saved = content
		}
	}
	if err != nil {
		return fmt.Errorf("keep the kills left untold in %s: %w", keeper.State, err)
	}
	return nil
}

// keep saves and tells what failed.
func (keeper *Keeper) keep() {
	if err := keeper.save(); err != nil {
		keeper.warn("%v", err)
	}
}

// leave ends a service run: the deliveries on their way are waited for, then what stays untold is saved. With
// the limit turned off, as for the install that then stops this service, no later run may come: a last pass
// lifts it and tells, without waiting out the minute between two messages.
func (keeper *Keeper) leave(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	keeper.settle(ctx)
	if keeper.limitGB() == 0 {
		for _, state := range keeper.scopes {
			state.last = time.Time{}
		}
		_ = keeper.Pass(ctx) // it told its own faults
		keeper.settle(ctx)
	}
	keeper.keep()
}
