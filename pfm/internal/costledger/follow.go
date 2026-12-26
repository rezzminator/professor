package costledger

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// Follower reads one session's ledger again and again for a process that lives
// on: a file nobody wrote to is not opened, and one that grew by appending is
// parsed from the last whole line it read. Every answer is ForSession's own.
// The zero value has read nothing; an answer's rows are shared with the caller,
// who must not change them, and never change after it was returned.
type Follower struct {
	dir, sessionID      string
	calls, observations followed
	ledger              Ledger
}

// ForSession is ForSession, and whether the ledger may differ from the last
// answer.
func (follower *Follower) ForSession(dir, sessionID string) (ledger Ledger, changed bool, err error) {
	path, err := Path(dir, sessionID)
	if err != nil {
		return Ledger{}, true, err
	}
	if follower.dir != dir || follower.sessionID != sessionID {
		*follower = Follower{dir: dir, sessionID: sessionID}
	}
	called, err := follower.calls.read(path, sessionID)
	if err != nil {
		return Ledger{}, true, err
	}
	observed, err := follower.observations.read(
		filepath.Join(ObservationsDir(dir), sessionID+".jsonl"), sessionID)
	if err != nil {
		follower.calls = followed{} // its change was never told
		return Ledger{}, true, err
	}
	if called || observed {
		calls, observations := follower.calls.ledger, follower.observations.ledger
		if len(calls.Rows) == 0 {
			calls.Rows, observations.Rows = observations.Rows, nil // no copy of the one file there is
		}
		follower.ledger = Ledger{
			Present: calls.Present || observations.Present,
			Faults:  calls.Faults + observations.Faults,
			Rows:    append(slices.Clip(calls.Rows), observations.Rows...),
		}
	}
	return follower.ledger, called || observed, nil
}

// followed is one ledger file as far as it was read.
type followed struct {
	seen   bool
	stamp  filestamp.Stamp
	from   transcript.Resume
	rows   []Row // every whole line's row, before foldHalves
	handed int   // the leading rows an answer shares: rewriting one copies them first
	faults int
	index  map[string]int
	names  map[string]string
	halves bool // a row without a request id: foldHalves may join it
	ledger Ledger
}

// read brings the file to its end and reports whether its ledger may have
// changed. A failure forgets the file: the next read starts at its top.
func (file *followed) read(path, sessionID string) (changed bool, err error) {
	defer func() {
		if err != nil {
			*file = followed{}
		}
	}()
	stamp, err := filestamp.Of(path)
	if err != nil {
		return true, fmt.Errorf("cost ledger: open %s: %w", path, err)
	}
	if file.seen && stamp == file.stamp {
		return false, nil
	}
	if stamp.Absent() {
		*file = followed{seen: true}
		return true, nil
	}
	var long error
	var torn []byte // a last line cut mid-write: answered, and read again once whole
	next, _, err := transcript.ResumeLines(path, file.from, time.Time{}, func(start int64) {
		if start == 0 {
			*file = followed{index: map[string]int{}, names: map[string]string{}}
		}
	}, func(line []byte, complete bool) {
		if len(line) >= maxLineBytes {
			long = bufio.ErrTooLong
			return
		}
		if !complete {
			torn = bytes.Clone(line)
			return
		}
		file.line(line, sessionID)
	})
	var opened *transcript.OpenError
	switch {
	case errors.As(err, &opened) && errors.Is(err, fs.ErrNotExist): // gone since the stat
		*file = followed{}
		return true, nil
	case errors.As(err, &opened):
		return true, fmt.Errorf("cost ledger: open %s: %w", path, opened.Err)
	case err != nil || long != nil:
		return true, fmt.Errorf("cost ledger: read %s: %w", path, errors.Join(err, long))
	}
	file.seen, file.stamp, file.from = true, stamp, next
	answered := *file
	if torn != nil {
		answered = file.withCut(torn, sessionID)
	}
	rows := slices.Clip(answered.rows)
	if answered.halves {
		rows = foldHalves(slices.Clone(rows)) // it rewrites what it is given
	} else {
		file.handed = len(file.rows)
	}
	file.ledger = Ledger{Present: true, Rows: rows, Faults: answered.faults}
	return true, nil
}

// withCut is file with the cut line folded in, file itself left as it was.
func (file *followed) withCut(line []byte, sessionID string) followed {
	view := *file
	view.rows = slices.Clip(file.rows) // an append copies
	view.handed = len(view.rows)       // and so does a rewrite
	view.index, view.names = maps.Clone(file.index), maps.Clone(file.names)
	view.line(line, sessionID)
	return view
}

// line folds one ledger line.
func (file *followed) line(line []byte, sessionID string) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	var row Row
	if err := json.Unmarshal(line, &row); err != nil || !bytes.HasPrefix(line, []byte("{")) ||
		row.SessionID != sessionID {
		file.faults++
		return
	}
	// The words every row repeats are held once: a follower keeps its rows.
	for _, word := range []*string{
		&row.SessionID, &row.AgentID, &row.ParentAgentID, &row.QuerySource, &row.Model, &row.Speed, &row.Effort,
		&row.Join,
	} {
		if held, ok := file.names[*word]; ok {
			*word = held
		} else {
			file.names[*word] = *word
		}
	}
	file.halves = file.halves || row.RequestID == ""
	id := row.Identity()
	if id == "" {
		file.rows = append(file.rows, row)
		return
	}
	at, seen := file.index[id]
	switch {
	case !seen:
		file.index[id] = len(file.rows)
		file.rows = append(file.rows, row)
	case joinRank(row.Join) >= joinRank(file.rows[at].Join):
		if at < file.handed {
			file.rows, file.handed = slices.Clone(file.rows), 0
		}
		file.rows[at] = row
	}
}
