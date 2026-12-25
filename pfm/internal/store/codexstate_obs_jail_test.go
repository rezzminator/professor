//go:build jail

package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestReadCodexThreadsRecordsForeignReadsUnderTheDBComponent: the Codex
// state store is read through the db door — kind=codex records for the
// column probe and the threads read; the first user message (a prompt) in
// the store never reaches the file.
func TestReadCodexThreadsRecordsForeignReadsUnderTheDBComponent(t *testing.T) {
	ctx, recorder := obs.Test(t)
	root := t.TempDir()
	testjail.DatabaseFiles(t, root) // only a file has the change stamp a repeated read is spared by
	buildCodexState(t, filepath.Join(root, "state_4.sqlite"), codexStateThread{
		ID: "thread-1", RolloutPath: "/codex/sessions/rollout.jsonl", CWD: "/work", Name: "n",
		FirstUserMessage: "PLANTED first prompt", ThreadSource: "user", CreatedAt: 100, UpdatedAt: 100,
	})
	// Asked again before any commit, the store is not read again.
	for range 2 {
		threads, err := ReadCodexThreads(ctx, []string{filepath.Join(root, "state_4.sqlite")})
		if err != nil || len(threads) != 1 || threads[0].ID != "thread-1" {
			t.Fatalf("ReadCodexThreads() = %+v, %v; want thread-1 alone", threads, err)
		}
	}
	var pragma, threads int
	for _, record := range recorder.Records() {
		kind, _ := record.Field("kind")
		if record.Message != "db.statement" || kind != "codex" {
			continue
		}
		if comp, _ := record.Field(obs.FieldComp); comp != "db" {
			t.Fatalf("comp = %v", comp)
		}
		switch op, _ := record.Field("op"); op {
		case "pragma":
			pragma++
		case "select":
			if table, _ := record.Field("table"); table != "threads" {
				t.Fatalf("table = %v, want threads", table)
			}
			threads++
		}
	}
	if pragma != 1 || threads != 1 {
		t.Fatalf("pragma=%d threads=%d, want one each: %s", pragma, threads, recorder.Raw())
	}
	if strings.Contains(recorder.Raw(), "PLANTED") {
		t.Fatalf("store content reached the file: %s", recorder.Raw())
	}

	// A commit ends the spared read: the next answer holds it.
	owner, err := sqlitedb.OpenReadWrite(filepath.Join(root, "state_4.sqlite"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = owner.ExecContext(ctx, "UPDATE threads SET name='renamed' WHERE id='thread-1'")
	if err := errors.Join(err, owner.Close()); err != nil {
		t.Fatal(err)
	}
	renamed, err := ReadCodexThreads(ctx, []string{filepath.Join(root, "state_4.sqlite")})
	if err != nil || len(renamed) != 1 || renamed[0].Name != "renamed" {
		t.Fatalf("ReadCodexThreads() after a commit = %+v, %v; want thread-1 renamed", renamed, err)
	}
	t.Run("a saved read follows a commit", savedCodexStateFollowsACommit)
}

// savedCodexStateFollowsACommit: another process's read is served while the
// store is as it was, and a commit made a moment before the next read is in it.
func savedCodexStateFollowsACommit(t *testing.T) {
	ctx, recorder := obs.Test(t)
	savedRowsCache(t, 1)
	file := filepath.Join(t.TempDir(), "state_4.sqlite")
	buildCodexState(t, file, codexStateThread{
		ID: "thread-1", RolloutPath: "/codex/sessions/rollout.jsonl", CWD: "/work", Name: "first", ThreadSource: "user",
		CreatedAt: 100, UpdatedAt: 100,
	})
	settled := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, settled, settled); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct{ rename, want, reads string }{
		{"", "first", "1"}, {"", "first", "1"}, {"second", "second", "2"},
	} {
		if step.rename != "" {
			owner, err := sqlitedb.OpenReadWrite(file, time.Second)
			if err != nil {
				t.Fatal(err)
			}
			_, err = owner.ExecContext(ctx, "UPDATE threads SET name=?", step.rename)
			if err := errors.Join(err, owner.Close()); err != nil {
				t.Fatal(err)
			}
		}
		codexStateReads.Clear() // a process of its own holds no read
		withRowStore(t, ctx, func(ctx context.Context, store *Store) error {
			threads, err := store.CodexThreads(ctx, []string{file})
			if err == nil && (len(threads) != 1 || threads[0].Name != step.want) {
				err = fmt.Errorf("CodexThreads() = %+v, want thread-1 named %s", threads, step.want)
			}
			return err
		})
		reads := 0
		for _, record := range recorder.Records() {
			if record.Fields["kind"] == "codex" && record.Fields["table"] == "threads" {
				reads++
			}
		}
		if fmt.Sprint(reads) != step.reads {
			t.Fatalf("after reading %q the store was read %d times, want %s", step.want, reads, step.reads)
		}
	}
}
