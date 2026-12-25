package store

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestCodexStateIsSavedOnceSettled: a state store's read is saved only when the
// store and its log lay unwritten a minute, and serves only the same store at
// the same change stamp.
func TestCodexStateIsSavedOnceSettled(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	testwait.ProcessClock(t, clock.NewFake(now))
	for _, test := range []struct {
		name               string
		storeAge, logAge   time.Duration
		askedFile, askedAt string
		want               bool
	}{
		{"settled a minute", time.Minute, time.Minute, "", "stamp", true},
		{"written since", time.Minute - 1, time.Hour, "", "stamp", false},
		{"its log written since", time.Hour, time.Minute - 1, "", "stamp", false},
		{"changed after the save", time.Hour, time.Hour, "", "later stamp", false},
		{"no stamp to trust", time.Hour, time.Hour, "", "", false},
		{"another store", time.Hour, time.Hour, "state_6.sqlite", "stamp", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			savedRowsCache(t, 1)
			root := t.TempDir()
			file := filepath.Join(root, "state_5.sqlite")
			for path, age := range map[string]time.Duration{file: test.storeAge, file + "-wal": test.logAge} {
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
					t.Fatal(err)
				}
			}
			threads := []CodexThread{
				{ID: "a", Name: "né", CreatedAt: 1, UserThread: true, Renamed: true, StateFile: file},
				{ID: "b", FirstPrompt: "ask\nmore", RolloutPath: "/r", ActivityAt: -2, Archived: true, StateFile: file},
			}
			withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
				store.saveCodexState(ctx, file, "stamp", threads)
				return nil
			})
			asked := file
			if test.askedFile != "" {
				asked = filepath.Join(root, test.askedFile)
			}
			withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
				got, found := store.savedCodexState(ctx, asked, test.askedAt)
				var want []CodexThread
				if test.want {
					want = threads
				}
				if found != test.want || !reflect.DeepEqual(got, want) {
					t.Errorf("saved read of %s at %q = %+v found=%t, want %+v", asked, test.askedAt, got, found, want)
				}
				return nil
			})
		})
	}
}
