package herdr

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var errMalformedWatermark = errors.New("holds a malformed retention watermark")

func readLostErrors(dir, name string) (time.Time, error) {
	read, err := readReporterLog(dir, name, "", time.Time{})
	if err != nil {
		return time.Time{}, err
	}
	records := read.records
	if read.malformed+read.tail > 0 || len(records) != 1 || records[0].Message != "bounded retention discarded errors" {
		return time.Time{}, fmt.Errorf("herdr error log: %s %w", filepath.Join(dir, name), errMalformedWatermark)
	}
	return records[0].At, nil
}

// reporterRead is one log file's read: records at or after since; malformed,
// the torn lines whose next well-formed line is at or after since; tail, the
// torn lines no well-formed line follows in the file, left to the caller; first,
// the file's first well-formed stamp; written, the read file's mtime, taken from
// the open handle so a rename after the read cannot make it unknowable.
type reporterRead struct {
	records   []ErrorRecord
	malformed int
	tail      int
	first     reporterStamp
	written   time.Time
}

type reporterStamp struct {
	at    time.Time
	found bool
}

type reporterTail struct {
	name, base string
	count      int
	written    time.Time
}

// readReporterLog reads one log file: a torn line is counted and skipped, never
// the end of every record after it, and it counts only while the next
// well-formed line is not older than since, so it leaves the window with the
// errors around it.
func readReporterLog(dir, name, session string, since time.Time) (reporterRead, error) {
	path := filepath.Join(dir, name)
	file, err := OpenStateFile(dir, name, os.O_RDONLY, "herdr error log")
	if err != nil {
		return reporterRead{}, fmt.Errorf("herdr error log: open %s: %w", path, err)
	}
	var read reporterRead
	info, err := file.Stat()
	if err != nil {
		return reporterRead{}, errors.Join(fmt.Errorf("herdr error log: stat %s: %w", path, err), file.Close())
	}
	read.written = info.ModTime()
	scanner := bufio.NewScanner(file)
	// A torn log can hold one unbroken run as long as the rotation bound.
	scanner.Buffer(nil, ErrorLogBytes+ErrorMessageBytes+64)
	for scanner.Scan() {
		stamp, message, found := strings.Cut(scanner.Text(), "\t")
		at, parseErr := time.Parse(time.RFC3339, stamp)
		if !found || parseErr != nil {
			read.tail++
			continue
		}
		if !read.first.found {
			read.first = reporterStamp{at: at, found: true}
		}
		if !at.Before(since) {
			read.malformed += read.tail
		}
		read.tail = 0
		if !strings.HasPrefix(message, "INFO\t") && !at.Before(since) {
			read.records = append(read.records, ErrorRecord{Session: session, At: at, Message: message, LogPath: path})
		}
	}
	if err := errors.Join(scanner.Err(), file.Close()); err != nil {
		return reporterRead{}, fmt.Errorf("herdr error log: read %s: %w", path, err)
	}
	return read, nil
}
