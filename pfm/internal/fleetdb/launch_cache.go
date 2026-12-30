package fleetdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// ompCache5MPrefix keys the meta row, by session id, of an omp chat started with a 5m choice. launch.cache1h is
// 0 for that chat and for one started with no choice alike, and a third value there needs a schema version,
// which locks older pfm binaries out of the database.
const ompCache5MPrefix = "omp-cache-5m:"

// CacheChoice is the prompt cache the chat was started with, true for 1h, nil for an omp chat started with no
// choice: what omp then does depends on its login and its own settings.
func (launch Launch) CacheChoice() *bool {
	if launch.Engine == pfmengine.OMP && !launch.Cache1H && !launch.Cache5M {
		return nil
	}
	return &launch.Cache1H
}

// writeOMPCache keeps or clears the mark of launch's 5m choice.
func writeOMPCache(ctx context.Context, tx sqlitedb.Logged, launch Launch, at int64) error {
	if launch.Engine != pfmengine.OMP {
		return nil
	}
	statement, args := `DELETE FROM meta WHERE key=?`, []any{ompCache5MPrefix + launch.SessionID}
	if launch.Cache5M {
		statement, args = `INSERT OR REPLACE INTO meta(key,val,updated_at) VALUES(?,'1',?)`, append(args, at)
	}
	_, err := tx.ExecContext(ctx, statement, args...)
	return err
}

// moveOMPCache gives to the mark of from, or its absence.
func moveOMPCache(ctx context.Context, tx sqlitedb.Logged, from, to string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key=?`, ompCache5MPrefix+to); err != nil {
		return err
	}
	_, err := tx.ExecContext(
		ctx, `UPDATE meta SET key=? WHERE key=?`, ompCache5MPrefix+to, ompCache5MPrefix+from,
	)
	return err
}

// launchTx runs write in one transaction: a launch and its mark change together.
func (s *Store) launchTx(ctx context.Context, write func(tx sqlitedb.Logged) error) (returnErr error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			returnErr = errors.Join(returnErr, fmt.Errorf("roll back: %w", err))
		}
	}()
	if err := write(sqlitedb.Logged{DB: tx, Kind: kind}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}
