package store

import (
	"context"
	"fmt"
	"hash/crc32"
	"os"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// codexStateSettled is how long a state store must have lain unwritten before
// its read is saved: a running Codex commits every few seconds, and a commit
// within the file clock's tick of the stamp would leave it unchanged.
const codexStateSettled = time.Minute

// codexThreadFormat names the fields a saved read holds (codexThreadFields): a
// binary that saves others reads the store again.
const codexThreadFormat = "id name first_prompt title cwd rollout_path created_at activity_at " +
	"user_thread archived prompted source renamed"

func codexThreadFields(thread *CodexThread, fields []any) []any {
	return append(fields,
		&thread.ID, &thread.Name, &thread.FirstPrompt, &thread.Title, &thread.CWD, &thread.RolloutPath,
		&thread.CreatedAt, &thread.ActivityAt,
		&thread.UserThread, &thread.Archived, &thread.Prompted, &thread.Source, &thread.Renamed,
	)
}

// codexStateSnapshot is where file's read is saved, or "" when s is no file to
// save beside.
func (s *Store) codexStateSnapshot(file string) string {
	if s == nil {
		return ""
	}
	return rowSnapshotPath(s.path, fmt.Sprintf("codex-%08x", crc32.Checksum([]byte(file), snapshotSums)))
}

// savedCodexState returns the threads an earlier process read from file at stamp.
func (s *Store) savedCodexState(ctx context.Context, file, stamp string) ([]CodexThread, bool) {
	path := s.codexStateSnapshot(file)
	if path == "" || stamp == "" {
		return nil, false
	}
	_, threads, err := readSnapshot(path, file+" "+stamp, codexThreadFormat, codexThreadFields)
	if err != nil {
		snapshotUnread(ctx, path, err)
	}
	for index := range threads {
		threads[index].StateFile = file
	}
	return threads, threads != nil
}

// saveCodexState saves a settled read. A failure costs the next process its
// head start, nothing more: it is logged.
func (s *Store) saveCodexState(ctx context.Context, file, stamp string, threads []CodexThread) {
	path := s.codexStateSnapshot(file)
	if path == "" || stamp == "" || s.readOnly {
		return
	}
	for _, written := range []string{file, file + "-wal"} {
		if info, err := os.Stat(written); err == nil && clock.Real.Now().Sub(info.ModTime()) < codexStateSettled {
			return
		}
	}
	header := snapshotHeader{ID: file + " " + stamp, Format: codexThreadFormat}
	if err := writeSnapshot(path, header, threads, codexThreadFields); err != nil {
		obs.Logger(ctx).Warn("store.row_snapshot.unsaved", "path", path, obs.FieldErr, err.Error())
	}
}
