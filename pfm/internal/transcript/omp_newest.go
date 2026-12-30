package transcript

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// ompNewest is a Reader's fold of an omp session file's newest entry on its
// active branch, allOMP's last, kept as records are appended. A child is
// written after its parent, so the newest entry between a record and the root
// is known at that record: its own, else its parent's. The fold holds where
// each of those lies, never the entries, so a rewind costs one line's read.
//
// A place is a line's offset plus one; 0 is no entry.
type ompNewest struct {
	places map[string]int64 // by record id, the newest entry from it to the root
	// The newest record of the tree, whose place joins places at keep.
	id    string
	place int64
	leaf  string // the leaf it leaves active
	own   int64  // the place of the newest record that is its own leaf
	loose int64  // the newest entry outside the tree
	// entry is the one last read, at entryPlace.
	entry      Entry
	entryPlace int64
}

// at is the place of the record id names; known is false when no record has that id.
func (fold *ompNewest) at(id string) (place int64, known bool) {
	if id == fold.id {
		return fold.place, id != ""
	}
	place, known = fold.places[id]
	return place, known
}

// with is the fold after line, which starts at offset. It leaves fold as it was.
func (fold ompNewest) with(line []byte, offset int64, maxBytes int) ompNewest {
	record, ok := DecodeOMPRecord(line)
	if !ok {
		return fold
	}
	place := int64(0)
	if entries := ompEntries(&record); len(entries) != 0 {
		place = offset + 1
		fold.entry, fold.entryPlace = capEntry(entries[len(entries)-1], maxBytes), place
	}
	node, inTree := record.Node()
	if !inTree {
		fold.loose = max(fold.loose, place)
		return fold
	}
	if place == 0 && node.Parent != "" {
		// As OMPActive: past a parent the file lacks, the branch goes on from the entry written before.
		var known bool
		if place, known = fold.at(node.Parent); !known {
			place = fold.place
		}
	}
	fold.id, fold.place, fold.leaf = node.ID, place, node.Leaf
	if node.Leaf == node.ID {
		fold.own = place
	}
	return fold
}

// keep records the newest record's place for the records to come.
func (fold *ompNewest) keep() {
	if fold.id == "" {
		return
	}
	if fold.places == nil {
		fold.places = map[string]int64{}
	}
	fold.places[fold.id] = fold.place
}

// newest is the place of the newest entry on the active branch, by OMPActive's choice of leaf.
func (fold *ompNewest) newest() int64 {
	place := int64(0)
	if fold.leaf != "" {
		var known bool
		if place, known = fold.at(fold.leaf); !known {
			place = fold.own
		}
	}
	return max(place, fold.loose)
}

// answerOMP puts the active branch's newest entry in the reading, the partial
// line read as in answer. An entry the branch went back to is read again from
// file; whole is true when its line holds none any more, a file rewritten
// under the fold.
func (next *cursor) answerOMP(file *os.File, fragment []byte, maxBytes int) (whole bool, err error) {
	fold := next.omp.with(fragment, next.offset, maxBytes)
	place := fold.newest()
	if place != 0 && place != fold.entryPlace {
		start := place - 1
		line, err := bufio.NewReader(io.NewSectionReader(file, start, foldMaxLine)).ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, fmt.Errorf("read omp session %s: %w", file.Name(), err)
		}
		entry, ok := parseCapped(bytes.TrimSpace(line), string(pfmengine.OMP), maxBytes)
		if !ok {
			return true, nil
		}
		fold.entry = entry
		next.omp.entry, next.omp.entryPlace = entry, place
	}
	next.reading.Last, next.reading.HasLast = Entry{}, place != 0
	if place != 0 {
		next.reading.Last = fold.entry
	}
	return false, nil
}
