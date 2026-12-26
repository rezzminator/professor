package transcript

import (
	"context"
	"fmt"
	"os"
)

// ReadNewest reads a transcript whole: ReadMeta, then Tail's newest entry.
func ReadNewest(ctx context.Context, path, engine string, maxBytes int) (Reading, error) {
	meta, err := ReadMeta(path, engine)
	if err != nil {
		return Reading{}, err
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
