package fleetdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

type Launch struct {
	SessionID  string
	Engine     pfmengine.ID
	Account    int
	Cache1H    bool
	Cache5M    bool // an omp chat started with a 5m choice, for no other engine (CacheChoice)
	LaunchedAt int64
	UpdatedAt  int64
}

var ErrNoLaunch = errors.New("no launch record")

type Launches struct{ db *sql.DB }

// RecordLaunch writes a launch, which MoveLaunch alone rekeys. The first record creates and migrates
// shared state; later records preserve the first launch timestamp.
func RecordLaunch(ctx context.Context, values paths.Values, launch Launch, at int64) (returnErr error) {
	state := OpenSharedState(ctx, values)
	defer func() {
		if err := state.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close launch database: %w", err))
		}
	}()
	if err := state.Degraded(); err != nil {
		return fmt.Errorf("record launch %s: %w", launch.SessionID, err)
	}
	cache1h := 0
	if launch.Cache1H {
		cache1h = 1
	}
	err := state.launchTx(ctx, func(tx sqlitedb.Logged) error {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO launch(session_id,engine,account,cache1h,launched_at,updated_at)
VALUES(?,?,?,?,?,?)
ON CONFLICT(session_id) DO UPDATE SET
  engine=excluded.engine,
  account=excluded.account,
  cache1h=excluded.cache1h,
  updated_at=excluded.updated_at`,
			launch.SessionID, string(launch.Engine), launch.Account, cache1h, at, at); err != nil {
			return err
		}
		return writeOMPCache(ctx, tx, launch, at)
	})
	if err != nil {
		return fmt.Errorf("record launch %s: %w", launch.SessionID, err)
	}
	return nil
}

// MoveLaunch gives the record engine's chat was launched under, from, to the session its engine began, to.
// Without such a record, or before any launch was recorded, it changes nothing.
func MoveLaunch(
	ctx context.Context, values paths.Values, engine pfmengine.ID, from, to string, at int64,
) (returnErr error) {
	if from == to {
		return nil
	}
	if _, err := os.Stat(values.StateDB); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	state := OpenSharedState(ctx, values)
	defer func() {
		if err := state.Close(); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close launch database: %w", err))
		}
	}()
	if err := state.Degraded(); err != nil {
		return fmt.Errorf("move launch %s to %s: %w", from, to, err)
	}
	err := state.launchTx(ctx, func(tx sqlitedb.Logged) error {
		result, err := tx.ExecContext(
			ctx,
			`UPDATE OR REPLACE launch SET session_id=?, updated_at=? WHERE session_id=? AND engine=?`,
			to,
			at,
			from,
			string(engine),
		)
		if err != nil {
			return err
		}
		if moved, err := result.RowsAffected(); err != nil || moved == 0 || engine != pfmengine.OMP {
			return err
		}
		return moveOMPCache(ctx, tx, from, to)
	})
	if err != nil {
		return fmt.Errorf("move launch %s to %s: %w", from, to, err)
	}
	return nil
}

// OpenLaunches opens the existing state file read-only, without migrating it.
func OpenLaunches(_ context.Context, values paths.Values) (*Launches, error) {
	if _, err := os.Stat(values.StateDB); errors.Is(err, os.ErrNotExist) {
		return &Launches{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect launch database %s: %w", values.StateDB, err)
	}
	db, err := sqlitedb.OpenReadOnly(values.StateDB, sqlitedb.StoreBusyTimeout)
	if err != nil {
		return nil, fmt.Errorf("open launch database %s: %w", values.StateDB, err)
	}
	return &Launches{db: db}, nil
}

// LaunchFor is the only launch reader. Missing rows and pre-v2 files share the
// same absence result; corrupt files and other query failures remain errors.
func (l *Launches) LaunchFor(ctx context.Context, sessionID string) (Launch, error) {
	if l.db == nil {
		return Launch{}, ErrNoLaunch
	}
	launch, err := scanLaunch(l.db.QueryRowContext(ctx, launchSelect+` WHERE session_id=?`, sessionID))
	if errors.Is(err, sql.ErrNoRows) || launchTableMissing(err) {
		return Launch{}, ErrNoLaunch
	}
	if err != nil {
		return Launch{}, fmt.Errorf("read launch %s: %w", sessionID, err)
	}
	return launch, nil
}

// All is every launch record by session id, in one read: LaunchFor for a
// caller that looks up a whole fleet's rows. Absence reads as LaunchFor's does.
func (l *Launches) All(ctx context.Context) (map[string]Launch, error) {
	launches := make(map[string]Launch)
	if l.db == nil {
		return launches, nil
	}
	rows, err := l.db.QueryContext(ctx, launchSelect)
	if launchTableMissing(err) {
		return launches, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read launches: %w", err)
	}
	err = sqlitedb.Each(rows, "read launches", "close launch rows", func(rows *sql.Rows) error {
		launch, err := scanLaunch(rows)
		if err != nil {
			return fmt.Errorf("read launches: %w", err)
		}
		launches[launch.SessionID] = launch
		return nil
	})
	if err != nil {
		return nil, err
	}
	return launches, nil
}

const launchSelect = `SELECT session_id,engine,account,cache1h,launched_at,updated_at,
 EXISTS(SELECT 1 FROM meta WHERE key='` + ompCache5MPrefix + `'||session_id) FROM launch`

func launchTableMissing(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no such table: launch")
}

func scanLaunch(row interface{ Scan(...any) error }) (Launch, error) {
	var launch Launch
	var engine string
	var cache1h int
	err := row.Scan(
		&launch.SessionID, &engine, &launch.Account, &cache1h, &launch.LaunchedAt, &launch.UpdatedAt, &launch.Cache5M,
	)
	launch.Engine = pfmengine.ID(engine)
	launch.Cache1H = cache1h == 1
	return launch, err
}

func (l *Launches) Close() error {
	if l.db == nil {
		return nil
	}
	return l.db.Close()
}
