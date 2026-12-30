package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"slices"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// SyncOMP runs omp's incremental session pass over {root}/sessions/*/*.jsonl.
// A file omp appended to is read on from its last whole line, its head always
// again: the title is rewritten in place there. A file that cannot be read as a
// session keeps its row, or gets one, with the reason in Fault.
func SyncOMP(ctx context.Context, database *store.Store, roots []string, counters *Counters) (returnErr error) {
	if counters.options.PriorityOnly {
		return nil
	}
	parser, err := ompParser.begin(ctx, database)
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, parser.end()) }()
	forceFull := counters.options.Full || parser.reparse
	existing, err := database.OMPSessions(ctx)
	if err != nil {
		return err
	}
	files, complete, err := listOMPSessions(ctx, roots)
	if err != nil {
		return err
	}
	counters.FilesSeen += len(files)
	byPath := make(map[string]*store.OMPSession, len(existing))
	for index := range existing {
		byPath[existing[index].Path] = &existing[index]
	}

	// A session id has one row: of two files that hold it, the last written.
	newest := make(map[string]int64, len(files))
	updates := make(map[string]store.OMPSession)
	claim := func(id string, mtimeNS int64) bool {
		if held, found := newest[id]; found && held >= mtimeNS {
			return false
		}
		newest[id] = mtimeNS
		delete(updates, id)
		return true
	}
	for _, file := range files {
		previous, found := indexedRow(byPath, file.Path)
		if shouldSkip(file, found, previous.Size, previous.MTimeNS, forceFull) {
			counters.FilesSkipped++
			claim(previous.ID, file.MTimeNS)
			continue
		}
		read, err := readOMPSession(ctx, file, previous, found && !forceFull && !parser.older)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed since the listing: gone, not unread
		}
		counters.BytesRead += read.bytes
		if read.delta {
			counters.DeltaParsed++
		} else {
			counters.FullParsed++
		}
		if err != nil {
			warnUnreadable(ctx, "omp session", file.Path, err)
			read.session = faultedOMPSession(file, *previous, err)
		}
		if claim(read.session.ID, file.MTimeNS) {
			updates[read.session.ID] = read.session
		}
	}

	var deletes []string
	for index := range existing {
		if _, present := newest[existing[index].ID]; complete && !present {
			deletes = append(deletes, existing[index].ID)
		}
	}
	written := make([]store.OMPSession, 0, len(updates))
	for _, id := range slices.Sorted(maps.Keys(updates)) {
		written = append(written, updates[id])
	}
	if err := database.UpsertOMPSessions(ctx, written); err != nil {
		return err
	}
	if err := database.DeleteOMPSessions(ctx, deletes); err != nil {
		return err
	}
	counters.Deleted += len(deletes)
	counters.RowsTouched += len(written) + len(deletes)
	// A faulted row is never read on from, so it does not hold the generation back.
	if complete && parser.stamp {
		return ompParser.stamp(ctx, database)
	}
	return nil
}

// OMPSessionFile is the newest file of the chat sessionID under the omp agent
// directory root, by the id its name carries; "" when there is none. A
// sub-agent's file, nested deeper, is never one.
func OMPSessionFile(ctx context.Context, root, sessionID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	paths, errs := transcript.OMPSessions([]string{root})
	found, newest := "", int64(math.MinInt64)
	for _, path := range paths {
		if id, ok := pfmengine.OMPFileID(path); !ok || !strings.EqualFold(id, sessionID) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("stat omp session: %w", err))
			continue
		}
		if mtime := info.ModTime().UnixNano(); mtime > newest {
			found, newest = path, mtime
		}
	}
	if found == "" && len(errs) != 0 {
		return "", fmt.Errorf("look for omp session %s: %w", sessionID, errors.Join(errs...))
	}
	return found, nil
}

// listOMPSessions stats every chat's file under roots. complete is false when
// something could not be looked at, so no row is pruned for a missing file.
func listOMPSessions(ctx context.Context, roots []string) (files []diskFile, complete bool, err error) {
	paths, errs := transcript.OMPSessions(roots)
	for _, listErr := range errs {
		warnUnreadable(ctx, "omp sessions", strings.Join(roots, ", "), listErr)
	}
	complete = len(errs) == 0
	files = make([]diskFile, 0, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			warnUnreadable(ctx, "omp session", path, err)
			complete = false
			continue
		}
		files = append(files, diskFile{Path: path, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()})
	}
	return files, complete, nil
}
