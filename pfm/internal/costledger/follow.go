package costledger

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// Follower reads one session's ledger again and again for a process that lives
// on: a file nobody wrote to is not opened, and one that grew by appending is
// parsed from where the last read stopped. Every answer is ForSession's own.
// The zero value has read nothing; its rows are shared with the caller, who
// must not change them.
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
	rows   []Row // every line's row, before foldHalves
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
	torn := false
	next, _, err := transcript.ResumeLines(path, file.from, time.Time{}, func(start int64) {
		if start == 0 {
			*file = followed{index: map[string]int{}, names: map[string]string{}}
		}
	}, func(line []byte, complete bool) {
		if len(line) >= maxLineBytes {
			long = bufio.ErrTooLong
			return
		}
		torn = torn || !complete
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
	rows := file.rows
	if file.halves {
		rows = foldHalves(slices.Clone(rows)) // it rewrites what it is given
	}
	file.seen, file.stamp, file.from = true, stamp, next
	file.ledger = Ledger{Present: true, Rows: rows, Faults: file.faults}
	if torn {
		file.from = transcript.Resume{} // a row cut mid-write is folded in: the next change reads from the top
	}
	return true, nil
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
		file.rows[at] = row
	}
}
