package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// savedRowsCache opens a file cache of count transcripts and as many rollouts
// and reads both tables once, as a listing does; it returns the cache's path.
func savedRowsCache(t *testing.T, count int) string {
	t.Helper()
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	path := filepath.Join(root, "pfm-cache.db")
	t.Setenv(paths.EnvCacheDB, path)
	t.Setenv(paths.EnvStateDB, filepath.Join(root, "pfm.db"))
	withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
		if err := store.WithImmediateTx(ctx, func(tx *ImmediateTx) error {
			for index := range count {
				id := fmt.Sprintf("id-%04d", index)
				err := errors.Join(tx.UpsertTranscript(ctx, Transcript{
					UUID:         id,
					Path:         "/fixture/" + id,
					Size:         int64(index),
					MTimeNS:      1_700_000_000_000_000_000,
					ActivityNS:   -1,
					ParsedOffset: 7,
					CWD:          "/work/é",
					CustomTitle:  strings.Repeat("t", index%3),
					FirstPrompt:  "first\n" + id,
					PromptCount:  1,
					IsBG:         index%2 == 0,
					ContinuedIn:  fmt.Sprintf("id-%04d", index+1),
				}), tx.UpsertRollout(ctx, Rollout{
					ID: id, Path: "/rollout/" + id, Size: int64(index), CWD: "/work", UserThread: index%2 == 1,
					SessionID: "session", FirstPrompt: "ask " + id, LineageRoot: id,
				}))
				if err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		_, transcriptsErr := store.Transcripts(ctx)
		_, rolloutsErr := store.Rollouts(ctx)
		return errors.Join(transcriptsErr, rolloutsErr)
	}, WithRowCache())
	return path
}

// withRowStore runs do on a Store of its own, as another process would.
func withRowStore(
	t *testing.T, ctx context.Context, do func(context.Context, *Store) error, options ...OpenOption,
) {
	t.Helper()
	store := openFileTestStore(t, options...)
	if err := errors.Join(do(ctx, store), store.Close()); err != nil {
		t.Fatal(err)
	}
}

// Loaded rows own their bytes: the file they came from can change without
// changing them, so no load leaves the file mapped behind it.
func TestSavedRowsOwnTheirBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rows")
	fields := func(row *string, into []any) []any { return append(into, row) }
	want := []string{"first", "second"}
	if err := writeSnapshot(path, snapshotHeader{ID: "a", Format: "f"}, want, fields); err != nil {
		t.Fatal(err)
	}
	_, rows, err := readSnapshot(path, "a", "f", fields)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY, 0o600) // in place: no truncate, no rename
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.Write(bytes.Repeat([]byte("x"), int(info.Size())))
	if err := errors.Join(err, file.Close()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows loaded from %s read %q after the file changed, want %q", path, rows, want)
	}
}

// TestSavedRowsStartTheNextProcess: a process reads the rows an earlier one
// saved and then only what was written since; whatever makes the saved file
// another table's state, or no file at all, costs a whole read. What it answers
// is always the table as it stands, which a Store without a cache reads.
func TestSavedRowsStartTheNextProcess(t *testing.T) {
	const saved = snapshotLag + 1
	whole := []string{fmt.Sprint(saved)}
	edit := func(change func(content []byte) []byte) func(*testing.T, context.Context, *Store, string) error {
		return func(_ *testing.T, _ context.Context, _ *Store, file string) error {
			content, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			return os.WriteFile(file, change(content), 0o600)
		}
	}
	for _, test := range []struct {
		name   string
		change func(t *testing.T, ctx context.Context, store *Store, file string) error
		reads  []string // the rows each select on transcripts returned
		warned bool
	}{
		{name: "nothing written since"},
		{
			name: "one row written, one deleted",
			change: func(_ *testing.T, ctx context.Context, store *Store, _ string) error {
				return errors.Join(
					store.UpsertTranscript(ctx, Transcript{UUID: "id-0001", Path: "/fixture/id-0001", CustomTitle: "renamed"}),
					store.DeleteTranscript(ctx, "id-0003"),
				)
			},
			reads: []string{"1", "1", "512"},
		},
		{
			name: "a database that names another file",
			change: func(_ *testing.T, ctx context.Context, store *Store, _ string) error {
				return store.SetMeta(ctx, "row_snapshot_transcripts", "another")
			},
			reads: whole,
		},
		{
			name: "a database restored from before the save",
			change: func(_ *testing.T, ctx context.Context, store *Store, _ string) error {
				_, err := store.db.ExecContext(ctx, "UPDATE row_seq SET value=1 WHERE id=1")
				return err
			},
			reads: whole,
		},
		{
			name:   "no file",
			change: func(_ *testing.T, _ context.Context, _ *Store, file string) error { return os.Remove(file) },
			reads:  whole,
		},
		{
			name: "rows of another schema",
			change: edit(func(content []byte) []byte {
				return bytes.Replace(content, []byte(`"Format":"9 `), []byte(`"Format":"8 `), 1)
			}),
			reads: whole,
		},
		{
			name:   "an empty file",
			change: edit(func([]byte) []byte { return nil }),
			reads:  whole, warned: true,
		},
		{
			name:   "a file cut short",
			change: edit(func(content []byte) []byte { return content[:len(content)-1] }),
			reads:  whole, warned: true,
		},
		{
			name:   "a file with bytes after its rows",
			change: edit(func(content []byte) []byte { return append(content, 'x') }),
			reads:  whole, warned: true,
		},
		{
			name: "a flipped number",
			change: edit(func(content []byte) []byte {
				content[bytes.IndexByte(content, '\n')+1] ^= 2
				return content
			}),
			reads: whole, warned: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := savedRowsCache(t, saved)
			if test.change != nil {
				withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
					return test.change(t, ctx, store, path+".transcripts.rows")
				})
			}
			var got, want []Transcript
			var gotRollouts, wantRollouts []Rollout
			read := func(transcripts *[]Transcript, rollouts *[]Rollout) func(context.Context, *Store) error {
				return func(ctx context.Context, store *Store) (err error) {
					if *transcripts, err = store.Transcripts(ctx); err != nil {
						return err
					}
					*rollouts, err = store.Rollouts(ctx)
					return err
				}
			}
			ctx, recorder := obs.Test(t)
			withRowStore(t, ctx, read(&got, &gotRollouts), WithRowCache())
			reads := rowCacheReads(recorder, "transcripts")
			withRowStore(t, t.Context(), read(&want, &wantRollouts))
			if len(want) < saved-1 || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(gotRollouts, wantRollouts) {
				t.Fatalf("read from the saved rows: %d transcripts, %d rollouts differ from the tables' %d and %d",
					len(got), len(gotRollouts), len(want), len(wantRollouts))
			}
			if !reflect.DeepEqual(reads, test.reads) {
				t.Fatalf("transcripts selects returned rows %q, want %q", reads, test.reads)
			}
			warned := false
			for _, record := range recorder.Records() {
				warned = warned || record.Message == "store.row_snapshot.unreadable" && record.Level == "WARN"
			}
			if warned != test.warned {
				t.Fatalf("an unreadable file warned = %t, want %t: %s", warned, test.warned, recorder.Raw())
			}
		})
	}
}

// TestRowsAreSavedPastTheLag: a table is saved once a process read more than
// snapshotLag rows of it past the last save, a deleted row counting for many;
// a file that cannot be written is logged and costs no read its answer.
func TestRowsAreSavedPastTheLag(t *testing.T) {
	path := savedRowsCache(t, snapshotLag)
	file := path + ".transcripts.rows"
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%d rows were saved at %s (stat error %v), want none up to the lag", snapshotLag, file, err)
	}
	upsert := func(id string) func(context.Context, *Store) error {
		return func(ctx context.Context, store *Store) error {
			if err := store.UpsertTranscript(ctx, Transcript{UUID: id, Path: "/fixture/" + id}); err != nil {
				return err
			}
			transcripts, err := store.Transcripts(ctx)
			if err == nil && !strings.HasSuffix(transcripts[len(transcripts)-1].Path, id) {
				err = fmt.Errorf("the read after writing %s ends with %s", id, transcripts[len(transcripts)-1].Path)
			}
			return err
		}
	}
	if err := os.Mkdir(file, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, recorder := obs.Test(t)
	withRowStore(t, ctx, upsert("z1"), WithRowCache())
	if !slices.ContainsFunc(recorder.Records(), func(record obs.Record) bool {
		return record.Message == "store.row_snapshot.unsaved" && record.Level == "WARN"
	}) {
		t.Fatalf("a save refused at %s left no record: %s", file, recorder.Raw())
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	withRowStore(t, t.Context(), upsert("z2"), WithRowCache())
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("no rows saved past the lag: %v", err)
	}
	for _, step := range []struct {
		deleted int
		saved   bool
	}{{8, false}, {9, true}} { // 64 rows each: 512, then past it
		withRowStore(t, t.Context(), func(ctx context.Context, store *Store) error {
			for index := range step.deleted {
				if err := store.DeleteTranscript(ctx, fmt.Sprintf("id-%04d", index)); err != nil {
					return err
				}
			}
			_, err := store.Transcripts(ctx)
			return err
		}, WithRowCache())
		after, err := os.ReadFile(file)
		if err != nil || !bytes.Equal(before, after) != step.saved {
			t.Fatalf("after %d deletes %s was saved again = %t (error %v), want %t",
				step.deleted, file, !bytes.Equal(before, after), err, step.saved)
		}
	}
}
