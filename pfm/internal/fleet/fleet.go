// Package fleet reads the machine's chats, live and stored, into rows. Its
// front door is the Look an Enter takes at the picked chat.
//
//   - accounts.go reads and saves the primary account.
//   - codexpanes.go decides which thread each Codex pane holds.
//   - continuation.go follows a Claude chat into the session it continued in.
//   - data.go loads the index rows compose reads.
//   - gather.go reads the live chats.
//   - herdr.go proves the durable native seats and composes them.
//   - killmanager.go opens the kill manager and names its targets.
//   - look.go reads a Look's picked chat from its own index rows.
//   - opencode_window.go adds the OpenCode chats in Herdr windows a user opened by hand, omp_window.go the omp ones.
//   - reconcile.go binds Codex panes to their rollouts.
//   - scan.go scans the whole fleet.
package fleet

import (
	"context"
	"io"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// Look is one read of the machine's live chats, begun at the Enter that picks
// a chat: the picked row and the places its open files it under both compose
// from it. It runs no index delta of its own, for a caller that refreshed the
// index while its list was on screen.
type Look struct {
	database *store.Store
	env      Env
	stderr   io.Writer
	live     func() (gather.Snapshot, error)
	rows     map[string][]compose.Row // what Rows answered, by id
}

// StartLook begins the read and returns while it runs; Wait before closing database.
func StartLook(
	ctx context.Context, database *store.Store, runtime *pfmconfig.Runtime, stderr io.Writer,
) (*Look, error) {
	env, err := ResolveEnv(Request{View: compose.AllView, ReadOnly: true, Runtime: runtime})
	if err != nil {
		return nil, err
	}
	var sessions Data
	if sessions.OpenCodeSessions, err = database.OpenCodeSessions(ctx); err != nil {
		return nil, err
	}
	if sessions.OMPSessions, err = database.OMPSessions(ctx); err != nil {
		return nil, err
	}
	type read struct {
		live gather.Snapshot
		err  error
	}
	done := make(chan read, 1)
	go func() {
		live, err := Gather(ctx, database, env, sessions, true, PrintWarn(stderr), stderr)
		done <- read{live, err}
	}()
	live := sync.OnceValues(func() (gather.Snapshot, error) {
		result := <-done
		return result.live, result.err
	})
	return &Look{
		database: database, env: env, stderr: stderr, live: live, rows: map[string][]compose.Row{},
	}, nil
}

// Wait ends once the read has stopped using the database.
func (look *Look) Wait() { _, _ = look.live() }

// Row reads id's row, painted as kind, as it is now: from its own index rows,
// or, whenever they do not find the chat open to resume or live, from a full
// Scan, whose answer alone says a chat is gone or killed.
func (look *Look) Row(ctx context.Context, kind compose.Kind, id string) (compose.Row, bool, error) {
	rows, err := look.Rows(ctx, compose.EngineForKind(kind), id)
	if err != nil {
		return compose.Row{}, false, err
	}
	if row, found := rowOf(rows, id); found && !row.Killed {
		return row, true, nil
	}
	runtime := look.env.Runtime()
	scan, err := Scan(
		ctx,
		look.database,
		Request{View: compose.AllView, ReadOnly: true, Runtime: &runtime},
		look.stderr,
	)
	if err != nil {
		return compose.Row{}, false, err
	}
	row, found := rowOf(scan.Output.Rows, id)
	return row, found, nil
}

func rowOf(rows []compose.Row, id string) (compose.Row, bool) {
	for index := range rows {
		if rows[index].ID == id {
			return rows[index], true
		}
	}
	return compose.Row{}, false
}

// Scan composes request's view from the index as it stands and this look.
func (look *Look) Scan(ctx context.Context, request Request) (Result, error) {
	env, err := ResolveEnv(request)
	if err != nil {
		return Result{}, err
	}
	seats := startNativeSeats(ctx, env, request)
	defer seats()
	data, err := LoadDefaultData(ctx, look.database)
	if err != nil {
		return Result{}, err
	}
	live, err := look.live()
	if err != nil {
		return Result{}, err
	}
	if data, err = EnrichLive(ctx, look.database, data, live); err != nil {
		return Result{}, err
	}
	output, failures := composeNativeFleet(ctx, look.database, env, request, data, live, seats())
	return Result{Errors: append(env.Faults, failures...), Output: output, Live: live, Env: env, Data: data}, nil
}

// Rows composes the rows of id's chat, and every live chat beside them; none
// when its own index rows are not enough, and only a full scan can answer. A
// second call for id answers what the first read.
func (look *Look) Rows(ctx context.Context, engine pfmengine.ID, id string) ([]compose.Row, error) {
	key := string(engine) + "/" + id
	if rows, read := look.rows[key]; read {
		return rows, nil
	}
	data, loaded, enough, err := look.pickedData(ctx, engine, id)
	if err != nil || !enough {
		return nil, err
	}
	seats, err := look.pickedSeats(ctx, engine, id, &data, loaded)
	if err != nil {
		return nil, err
	}
	live, err := look.live()
	if err != nil {
		return nil, err
	}
	if data, err = EnrichLive(ctx, look.database, data, live); err != nil {
		return nil, err
	}
	look.rows[key] = ComposeFleet(look.env, compose.AllView, data, live, seats...).Rows
	return look.rows[key], nil
}
