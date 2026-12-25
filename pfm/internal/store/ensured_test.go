package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// TestOpenEnsuresTheAdditiveSchemaOnce: an open whose cache already holds
// everything this binary ensures writes nothing, so it waits for no writer; one
// that another binary ensured last brings back what is missing.
func TestOpenEnsuresTheAdditiveSchemaOnce(t *testing.T) {
	savedRowsCache(t, 1)
	for _, test := range []struct {
		name, ensured string
		triggers      int
	}{
		{"ensured by this binary", ensuredSchema, 0},
		{"ensured by another", "another", 1},
	} {
		withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
			_, err := store.db.ExecContext(ctx, "DROP TRIGGER IF EXISTS transcripts_seq_insert")
			return errors.Join(err, store.SetMeta(ctx, "ensured_schema", test.ensured))
		})
		withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
			var triggers int
			if err := store.db.QueryRowContext(ctx,
				"SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name='transcripts_seq_insert'",
			).Scan(&triggers); err != nil {
				return err
			}
			if triggers != test.triggers {
				return fmt.Errorf(
					"%s: an open left %d of the dropped trigger, want %d",
					test.name,
					triggers,
					test.triggers,
				)
			}
			return nil
		})
	}
}
