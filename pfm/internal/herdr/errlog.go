package herdr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

// A reporter run from a tmux hook (`run-shell -b`) has its stderr discarded
// by tmux, so every reporter error is also appended to a per-session log in
// the pfm state directory, where `pfm doctor` reads it. One line per error:
// the RFC 3339 time, a tab, the message with newlines folded to spaces.
// Expected lifecycle outcomes carry an INFO column and never count as errors.

// ErrorLogSuffix ends the per-session log file name: {session}.log.
const ErrorLogSuffix = ".log"

// Messages are cut on a rune boundary, below the reader's 64 KiB line limit.
// A log that reached ErrorLogBytes rotates to .log.1 before the next append.
// Before replacing .log.1, .log.lost atomically records the newest discarded
// error time. This fixed-size watermark survives further INFO-only rotations.
// Readers and writers hold the directory flock for a coherent snapshot.
const (
	ErrorMessageBytes = 4096
	ErrorLogBytes     = 256 * 1024
)

// ErrorRecord is one logged reporter error, with the retained file holding it.
type ErrorRecord struct {
	Session string
	At      time.Time
	Message string
	LogPath string
}

// ErrorLogIncompleteError means errors within the requested window may be
// missing: bounded retention discarded them (Through), or retained history
// could not be read (Unread names each file and what in it). RecentErrors
// still returns every retained matching error it could read.
type ErrorLogIncompleteError struct {
	Since   time.Time
	Through time.Time // zero when no watermark proves a discard
	Unread  []string
}

func (gap *ErrorLogIncompleteError) Error() string {
	var causes []string
	if !gap.Through.IsZero() {
		causes = append(causes, "bounded retention discarded errors through "+gap.Through.UTC().Format(time.RFC3339))
	}
	causes = append(causes, gap.Unread...)
	return fmt.Sprintf("herdr error log: history incomplete since %s: %s",
		gap.Since.UTC().Format(time.RFC3339), strings.Join(causes, "; "))
}

// AppendError appends one error line to dir/{session}.log, creating dir.
func AppendError(dir, session string, at time.Time, message string) error {
	return appendReporterLog(dir, session, at, "", message)
}

// AppendInfo records an expected lifecycle outcome, not a reporter fault.
// The explicit level column leaves legacy, unlevelled errors readable.
func AppendInfo(dir, session string, at time.Time, message string) error {
	return appendReporterLog(dir, session, at, "INFO\t", message)
}

func lockReporterLogs(dir string, mode int) (*os.File, error) {
	lock, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("herdr error log: open %s to lock it: %w", dir, err)
	}
	for {
		err := syscall.Flock(int(lock.Fd()), mode)
		if err == nil {
			return lock, nil
		}
		if !errors.Is(err, syscall.EINTR) {
			return nil, errors.Join(fmt.Errorf("herdr error log: lock %s: %w", dir, err), lock.Close())
		}
	}
}

func appendReporterLog(dir, session string, at time.Time, level, message string) (returnErr error) {
	if dir == "" || session == "" || strings.ContainsAny(session, "/\x00") {
		return fmt.Errorf("herdr error log: dir %q session %q is not a plain log location", dir, session)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("herdr error log: create %s: %w", dir, err)
	}
	lock, err := lockReporterLogs(dir, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := lock.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("herdr error log: unlock %s: %w", dir, closeErr))
		}
	}()
	name := session + ErrorLogSuffix
	path := filepath.Join(dir, name)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("herdr error log: %s is not a regular file", path)
		}
		if info.Size() >= ErrorLogBytes {
			if err := recordDiscardedErrors(dir, name); err != nil {
				return err
			}
			if err := os.Rename(path, path+".1"); err != nil {
				return fmt.Errorf("herdr error log: rotate %s: %w", path, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("herdr error log: inspect %s: %w", path, err)
	}
	file, err := OpenStateFile(dir, name, os.O_APPEND|os.O_CREATE|os.O_RDWR, "herdr error log")
	if err != nil {
		return fmt.Errorf("herdr error log: open %s: %w", path, err)
	}
	folded := strings.Join(strings.Fields(message), " ")
	if len(folded) > ErrorMessageBytes {
		cut := ErrorMessageBytes
		for cut > 0 && !utf8.RuneStart(folded[cut]) {
			cut--
		}
		folded = folded[:cut]
	}
	line := at.UTC().Format(time.RFC3339) + "\t" + level + folded + "\n"
	info, err := file.Stat()
	if err != nil {
		return errors.Join(fmt.Errorf("herdr error log: stat %s: %w", path, err), file.Close())
	}
	// Same torn-tail rule as costledger.Append, kept apart: this writer cuts a failed write back and rotates under its own dir lock.
	if info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := file.ReadAt(last, info.Size()-1); err != nil {
			return errors.Join(fmt.Errorf("herdr error log: read last byte of %s: %w", path, err), file.Close())
		}
		if last[0] != '\n' {
			line = "\n" + line
		}
	}
	if n, err := file.WriteString(line); err != nil || n != len(line) {
		// A torn line would stay in the log for good: cut back to the size before the write.
		writeErr := fmt.Errorf("herdr error log: write %s (%d of %d bytes): %w", path, n, len(line), err)
		if truncErr := file.Truncate(info.Size()); truncErr != nil {
			writeErr = errors.Join(writeErr, fmt.Errorf("herdr error log: cut back %s: %w", path, truncErr))
		}
		return errors.Join(writeErr, file.Close())
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("herdr error log: close %s: %w", path, err)
	}
	return nil
}

// recordDiscardedErrors runs under the writer lock, before any history is
// replaced. Failure preserves that history. INFO-only loss needs no warning.
func recordDiscardedErrors(dir, name string) error {
	// A malformed watermark proves no time: the retained history rewrites it,
	// or no reporter error could ever be logged again.
	newest, err := readLostErrors(dir, name+".lost")
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errMalformedWatermark) {
		return err
	}
	read, err := readReporterLog(dir, name+".1", "", time.Time{})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	records := read.records
	for _, record := range records {
		if record.At.After(newest) {
			newest = record.At
		}
	}
	if newest.IsZero() {
		return nil
	}
	path := filepath.Join(dir, name+".lost")
	line := newest.UTC().Format(time.RFC3339) + "\tbounded retention discarded errors\n"
	if err := atomicfile.Write(path, []byte(line), 0o600); err != nil {
		return fmt.Errorf("herdr error log: record discarded history %s: %w", path, err)
	}
	return nil
}

// RecentErrors returns every retained error at or after since, newest first,
// excluding explicit INFO records. Legacy unlevelled lines remain errors.
// A missing dir is no errors; failed reads are errors, never empty success.
// An ErrorLogIncompleteError accompanies retained records when .log.lost
// proves the requested window lost errors. Loss predating these watermarks
// (written by older versions) cannot be reconstructed.
func RecentErrors(dir string, since time.Time) (records []ErrorRecord, returnErr error) {
	lock, err := lockReporterLogs(dir, syscall.LOCK_SH)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := lock.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("herdr error log: unlock %s: %w", dir, closeErr))
		}
	}()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("herdr error log: read %s: %w", dir, err)
	}
	var lostThrough time.Time
	var unread []string
	var tails []reporterTail
	firsts := map[string]reporterStamp{}
	for _, entry := range entries {
		name := entry.Name()
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".1"), ".lost")
		if !strings.HasSuffix(base, ErrorLogSuffix) {
			continue
		}
		if strings.HasSuffix(name, ".lost") {
			through, err := readLostErrors(dir, name)
			if errors.Is(err, errMalformedWatermark) {
				// Some loss happened; its extent cannot be read.
				unread = append(unread, filepath.Join(dir, name)+" "+errMalformedWatermark.Error())
				continue
			}
			if err != nil {
				return nil, err
			}
			if !through.Before(since) && through.After(lostThrough) {
				lostThrough = through
			}
			continue
		}
		session := strings.TrimSuffix(base, ErrorLogSuffix)
		read, err := readReporterLog(dir, name, session, since)
		if err != nil {
			return nil, err
		}
		if read.malformed > 0 {
			unread = append(
				unread,
				fmt.Sprintf("%s holds %d malformed line(s)", filepath.Join(dir, name), read.malformed),
			)
		}
		if read.tail > 0 {
			tails = append(tails, reporterTail{name: name, base: base, count: read.tail, written: read.written})
		}
		firsts[name] = read.first
		records = append(records, read.records...)
	}
	for _, tail := range tails {
		// A torn tail of the current log ages out with the file's last write.
		if tail.name == tail.base && tail.written.Before(since) {
			continue
		}
		// A torn line closing the rotated file ages with the first well-formed line after it, in the current file.
		if tail.name != tail.base {
			if next := firsts[tail.base]; next.found && next.at.Before(since) {
				continue
			}
			// With no well-formed line after it, the rotated file's own last write ages it.
			if !firsts[tail.base].found && tail.written.Before(since) {
				continue
			}
		}
		unread = append(unread, fmt.Sprintf("%s holds %d malformed line(s)", filepath.Join(dir, tail.name), tail.count))
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].At.After(records[j].At) })
	if !lostThrough.IsZero() || len(unread) > 0 {
		return records, &ErrorLogIncompleteError{Since: since, Through: lostThrough, Unread: unread}
	}
	return records, nil
}
