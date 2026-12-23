package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// rowCacheReads lists the rows each select on table returned, in order: a
// refresh after a write reads the written rows, then the table's count(*), one
// row, and the keys only when that count shows a delete.
func rowCacheReads(recorder *obs.Recorder, table string) []string {
	var reads []string
	for _, record := range recorder.Records() {
		if record.Message != "db.statement" || record.Fields["op"] != "select" || record.Fields["table"] != table {
			continue
		}
		reads = append(reads, fmt.Sprint(record.Fields["rows"]))
	}
	return reads
}

func transcriptStates(t *testing.T, ctx context.Context, store *Store) []string {
	t.Helper()
	transcripts, err := store.Transcripts(ctx)
	if err != nil {
		t.Fatalf("Transcripts() error = %v", err)
	}
	states := make([]string, 0, len(transcripts))
	for index := range transcripts {
		transcript := &transcripts[index]
		states = append(
			states,
			fmt.Sprintf("%s superseded=%t size=%d", transcript.UUID, transcript.Superseded, transcript.Size),
		)
	}
	return states
}

// TestRowCacheRereadsOnlyWrittenRows: a held Store reads a table whole once,
// then only the rows written since, nothing at all while nothing was written,
// and the keys only after a delete; what it returns is the table as it is. A
// write count that went back (a file restored in place) reads it whole again,
// and a Store opened without the cache reads whole every time.
func TestRowCacheRereadsOnlyWrittenRows(t *testing.T) {
	store := openTestStore(t, WithRowCache())
	ctx, recorder := obs.Test(t)
	upsert := func(uuid, continuedIn string, size int64) {
		t.Helper()
		if err := store.UpsertTranscript(ctx, Transcript{
			UUID: uuid, Path: "/fixture/" + uuid + ".jsonl", ContinuedIn: continuedIn, Size: size, PromptCount: 1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	upsert("a", "b", 10)
	upsert("c", "", 30)

	steps := []struct {
		name  string
		write func()
		want  []string
		reads []string
	}{
		{
			"first read is whole",
			func() {},
			[]string{"a superseded=false size=10", "c superseded=false size=30"},
			[]string{"2"},
		},
		{
			"no write reads nothing",
			func() {},
			[]string{"a superseded=false size=10", "c superseded=false size=30"},
			[]string{"2"},
		},
		{
			"a new successor supersedes its predecessor", func() { upsert("b", "", 20) },
			[]string{"a superseded=true size=10", "b superseded=false size=20", "c superseded=false size=30"},
			[]string{"2", "1", "1"},
		},
		{
			"an update reads its row alone", func() { upsert("c", "", 31) },
			[]string{"a superseded=true size=10", "b superseded=false size=20", "c superseded=false size=31"},
			[]string{"2", "1", "1", "1", "1"},
		},
		{"a delete reads the keys", func() {
			if err := store.DeleteTranscript(ctx, "b"); err != nil {
				t.Fatal(err)
			}
		}, []string{"a superseded=false size=10", "c superseded=false size=31"}, []string{"2", "1", "1", "1", "1", "0", "1", "2"}},
		{"a delete and an insert of equal count read the keys", func() {
			if err := store.DeleteTranscript(ctx, "a"); err != nil {
				t.Fatal(err)
			}
			upsert("d", "", 40)
		}, []string{"c superseded=false size=31", "d superseded=false size=40"}, []string{
			"2", "1", "1", "1", "1", "0", "1", "2", "1", "1", "2",
		}},
		{"a write count gone back reads whole", func() {
			if _, err := store.db.ExecContext(ctx, "UPDATE row_seq SET value=0 WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			upsert("c", "", 32)
		}, []string{"c superseded=false size=32", "d superseded=false size=40"}, []string{
			"2", "1", "1", "1", "1", "0", "1", "2", "1", "1", "2", "2",
		}},
	}
	for _, step := range steps {
		step.write()
		if got := transcriptStates(t, ctx, store); !reflect.DeepEqual(got, step.want) {
			t.Fatalf("%s: transcripts = %q, want %q", step.name, got, step.want)
		}
		if got := rowCacheReads(recorder, "transcripts"); !reflect.DeepEqual(got, step.reads) {
			t.Fatalf("%s: transcripts selects returned rows %q, want %q", step.name, got, step.reads)
		}
	}
}

// TestRowCacheReadsBesideAWriter: while another connection writes, every read
// is the table at one commit (its two rows, always written together, agree),
// and the first read after the last write returns it.
func TestRowCacheReadsBesideAWriter(t *testing.T) {
	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	t.Setenv(paths.EnvCacheDB, filepath.Join(root, "pfm-cache.db"))
	t.Setenv(paths.EnvStateDB, filepath.Join(root, "shared.db"))
	ctx := t.Context()
	writer, reader := openFileTestStore(t), openFileTestStore(t, WithRowCache())
	t.Cleanup(func() {
		if err := errors.Join(writer.Close(), reader.Close()); err != nil {
			t.Error(err)
		}
	})
	const last = 40
	write := func(size int64) error {
		return writer.WithImmediateTx(ctx, func(tx *ImmediateTx) error {
			for _, id := range []string{"a", "b"} {
				if err := tx.UpsertTranscript(
					ctx,
					Transcript{UUID: id, Path: "/fixture/" + id, Size: size},
				); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := write(0); err != nil {
		t.Fatal(err)
	}
	written := make(chan error, 1)
	go func() {
		for size := int64(1); size <= last; size++ {
			if err := write(size); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()
	for done := false; !done; {
		select {
		case err := <-written:
			if err != nil {
				t.Fatal(err)
			}
			done = true
		default:
		}
		transcripts, err := reader.Transcripts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(transcripts) != 2 || transcripts[0].Size != transcripts[1].Size {
			t.Fatalf("read beside the writer = %+v, want two rows of one commit", transcripts)
		}
		if done && transcripts[0].Size != last {
			t.Fatalf("read after the last write = size %d, want %d", transcripts[0].Size, last)
		}
	}
}

// TestStoreWithoutRowCacheReadsWhole: a Store that is not held keeps no rows
// between reads, so each read is the whole table.
func TestStoreWithoutRowCacheReadsWhole(t *testing.T) {
	store := openTestStore(t)
	ctx, recorder := obs.Test(t)
	if err := store.UpsertTranscript(ctx, Transcript{UUID: "a", Path: "/fixture/a.jsonl", PromptCount: 1}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := transcriptStates(t, ctx, store); !reflect.DeepEqual(got, []string{"a superseded=false size=0"}) {
			t.Fatalf("transcripts = %q, want the one written row", got)
		}
	}
	// A whole read (queryRows) records no row count; the cached path's first
	// read would record "1" and its second nothing.
	if got := rowCacheReads(recorder, "transcripts"); !reflect.DeepEqual(got, []string{"<nil>", "<nil>"}) {
		t.Fatalf("transcripts selects returned rows %q, want two whole reads", got)
	}
}
