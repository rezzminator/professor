package transcript

import (
	"bytes"
	"context"
	"fmt"
	"slices"
)

// tailOMP is Tail over an omp session file: it follows the active branch from
// the file's end, so it costs the tail. A branch it cannot follow to its root
// (a parent the file lacks, a leaf it does not hold) is read whole, as All reads it.
func tailOMP(ctx context.Context, path string, lastN, maxBytes int) ([]Entry, bool, error) {
	var (
		newest     []Entry
		truncated  bool
		wanted     string
		followed   bool // wanted is set, from the newest entry
		malformed  int
		linearFile bool // a file older than entry ids
	)
	err := eachLineBackward(ctx, path, func(line []byte) bool {
		record, ok := DecodeOMPRecord(line)
		if !ok {
			if line[len(line)-1] == '\n' && len(bytes.TrimSpace(line)) != 0 {
				malformed++
			}
			return true
		}
		node, inTree := record.Node()
		if !inTree {
			if record.Type == OMPSession || record.Type == OMPTitle {
				return true
			}
			linearFile = true
			return false
		}
		if !followed {
			wanted, followed = node.Leaf, true
		}
		if wanted == "" {
			return false
		}
		if node.ID != wanted {
			return true
		}
		wanted = node.Parent
		entries := ompEntries(&record)
		for _, entry := range slices.Backward(entries) {
			if len(newest) == lastN {
				truncated = true
				return false
			}
			newest = append(newest, capEntry(entry, maxBytes))
		}
		return true
	})
	if err != nil {
		return nil, false, err
	}
	if linearFile || (!truncated && wanted != "") {
		entries, err := allOMP(ctx, path)
		if err != nil {
			return nil, false, fmt.Errorf("read omp session whole: %w", err)
		}
		truncated = len(entries) > lastN
		entries = entries[max(0, len(entries)-lastN):]
		for index := range entries {
			entries[index] = capEntry(entries[index], maxBytes)
		}
		return entries, truncated, nil
	}
	warnMalformedLines(path, malformed)
	slices.Reverse(newest)
	return newest, truncated, nil
}
