package store

import (
	"context"
	"fmt"
	"hash/crc32"
	"os"
	"sync"
	"time"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// codexStateReads keeps each state store's threads as this process last read
// them. One scan asks for them up to three times (the index, the live-process
// resolver, the pane reconcile), and a long-lived process asks on every scan.
var codexStateReads sync.Map // file path -> *codexStateRead

type codexStateRead struct {
	mu      sync.Mutex // held through a read: a second asker waits for the first's
	stamp   string
	threads []CodexThread
}

// cachedCodexState returns file's threads, read again only once the store has
// changed (sqlitedb.ChangeStamp); a store with no stamp is read every time. The
// stamp is taken before the read, so a commit racing it costs the next caller a
// read, never a miss. The threads are shared: never written.
func cachedCodexState(ctx context.Context, database *Store, file string) ([]CodexThread, error) {
	entry, _ := codexStateReads.LoadOrStore(file, new(codexStateRead))
	held := entry.(*codexStateRead)
	held.mu.Lock()
	defer held.mu.Unlock()
	stamp := sqlitedb.ChangeStamp(file)
	if stamp == "" {
		return readCodexState(ctx, file)
	}
	if held.stamp == stamp {
		return held.threads, nil
	}
	threads, saved := savedCodexState(ctx, database, file, stamp)
	if !saved {
		var err error
		if threads, err = readCodexState(ctx, file); err != nil {
			return nil, err
		}
		saveCodexState(ctx, database, file, stamp, threads)
	}
	held.stamp, held.threads = stamp, threads
	return threads, nil
}

// codexThreadFields names the fields a saved read holds: a binary that saves
// others reads the store again.
const codexThreadFields = "id name first_prompt title cwd rollout_path created_at activity_at " +
	"user_thread archived prompted source renamed"

func codexThreadPointers(thread *CodexThread) []any {
	return []any{
		&thread.ID, &thread.Name, &thread.FirstPrompt, &thread.Title, &thread.CWD, &thread.RolloutPath,
		&thread.CreatedAt, &thread.ActivityAt,
		&thread.UserThread, &thread.Archived, &thread.Prompted, &thread.Source, &thread.Renamed,
	}
}

// codexStateSettled is how long a state store must have lain unwritten before
// its read is saved: a commit within the file clock's tick of the stamp would
// leave it unchanged.
const codexStateSettled = 2 * time.Second

// codexStateSnapshot is where file's read is saved, or "" when database is no
// file to save beside.
func codexStateSnapshot(database *Store, file string) string {
	if database == nil || sqlitedb.ChangeStamp(database.path) == "" {
		return ""
	}
	return fmt.Sprintf("%s.codex-%08x.rows", database.path, crc32.Checksum([]byte(file), snapshotTable))
}

// savedCodexState returns the threads an earlier process read from file at stamp.
func savedCodexState(ctx context.Context, database *Store, file, stamp string) ([]CodexThread, bool) {
	path := codexStateSnapshot(database, file)
	if path == "" {
		return nil, false
	}
	saved := readSnapshot(ctx, path, codexThreadPointers)
	if saved.ID != file+" "+stamp || saved.Columns != codexThreadFields {
		return nil, false
	}
	for index := range saved.rows {
		saved.rows[index].StateFile = file
	}
	return saved.rows, true
}

// saveCodexState saves a settled read. A failure costs the next process its
// head start, nothing more: it is logged.
func saveCodexState(ctx context.Context, database *Store, file, stamp string, threads []CodexThread) {
	path := codexStateSnapshot(database, file)
	if path == "" || database.readOnly {
		return
	}
	for _, written := range []string{file, file + "-wal"} {
		if info, err := os.Stat(written); err == nil && time.Since(info.ModTime()) < codexStateSettled {
			return
		}
	}
	header := snapshotHeader{ID: file + " " + stamp, Columns: codexThreadFields}
	if err := writeSnapshot(path, header, threads, codexThreadPointers); err != nil {
		obs.Logger(ctx).Warn("store.row_snapshot.unsaved", "path", path, obs.FieldErr, err.Error())
	}
}
