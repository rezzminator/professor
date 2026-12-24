package transcript

import (
	"context"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
)

// ReadNewest reads a transcript whole: ReadMeta, then Tail's newest entry.
func ReadNewest(ctx context.Context, path, engine string, maxBytes int) (Reading, error) {
	return newestReading(ctx, path, engine, maxBytes, true)
}

// newestReading is ReadNewest; without fold its Meta is the file's stat
// (SizeBytes, ModifiedUnixNS) and what readMetaBackward reads from its end,
// the transcript never folded whole (a compressed rollout, readable only from
// its start, is).
func newestReading(ctx context.Context, path, engine string, maxBytes int, fold bool) (Reading, error) {
	var meta Meta
	// A compressed rollout is readable only from its start.
	if fold || codexmeta.Compressed(path) {
		var err error
		if meta, err = ReadMeta(path, engine); err != nil {
			return Reading{}, err
		}
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return Reading{}, fmt.Errorf("stat transcript %s: %w", path, err)
		}
		meta.SizeBytes, meta.ModifiedUnixNS = info.Size(), info.ModTime().UnixNano()
		if err := readMetaBackward(ctx, path, engine, &meta); err != nil {
			return Reading{}, err
		}
	}
	betweenStatAndRead(path)
	entries, _, err := Tail(ctx, path, engine, 1, maxBytes)
	if err != nil {
		return Reading{}, err
	}
	// Tail may read records appended after ReadMeta's stat: the reading is
	// dated by a stat taken after both reads, never before its newest record.
	after, err := os.Stat(path)
	if err != nil {
		return Reading{}, fmt.Errorf("restat transcript: %w", err)
	}
	if modNS := after.ModTime().UnixNano(); modNS > meta.ModifiedUnixNS {
		meta.ModifiedUnixNS = modNS
	}
	reading := Reading{Meta: meta}
	if len(entries) > 0 {
		reading.Last, reading.HasLast = entries[len(entries)-1], true
	}
	return reading, nil
}

// StateReader is the Reader a status needs and nothing more: each Read is the
// newest entry, the file's stat and the facts readMetaBackward names, read
// from the file's end; no plain transcript is folded whole, so Meta holds
// nothing else. It keeps no cursors.
func StateReader() *Reader { return &Reader{stateOnly: true} }
