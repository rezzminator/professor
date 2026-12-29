//go:build linux

package gather

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// newestPID is the pid the kernel gave out last, the last word of loadavg; 0 for a jail's table.
func newestPID(root string) (int, error) {
	if jailRoot(root) != "" {
		return 0, nil
	}
	path := filepath.Join(paths.SystemProcRoot(), "loadavg")
	content, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	words := strings.Fields(string(content))
	if len(words) == 0 {
		return 0, fmt.Errorf("read %s: it is empty", path)
	}
	pid, err := strconv.Atoi(words[len(words)-1])
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", path, err)
	}
	return pid, nil
}

// pidEntries reads the process table's directory from the middle. The kernel lists it by pid and numbers the place of
// each entry with its pid and a fixed distance, which is measured, never assumed.
type pidEntries struct {
	measured bool
	distance int64 // from a pid to the place of its entry
	constant bool
}

// between is the living pids in from to last, by pid; known is false on a kernel that numbers its entries otherwise.
func (entries *pidEntries) between(from, last int) (pids []int, known bool, err error) {
	directory, err := os.Open(paths.SystemProcRoot())
	if err != nil {
		return nil, false, err
	}
	defer func() { err = errors.Join(err, directory.Close()) }()
	if !entries.measured {
		all, err := readEntries(directory, 0, math.MaxInt)
		if err != nil {
			return nil, false, err
		}
		entries.distance, entries.constant = distanceOf(all)
		entries.measured = true
	}
	if !entries.constant {
		return nil, false, nil
	}
	found, err := readEntries(directory, int64(from)+entries.distance, last)
	if err != nil {
		return nil, false, err
	}
	for _, one := range found {
		if one.pid >= from && one.pid <= last {
			pids = append(pids, one.pid)
		}
	}
	return pids, true, nil
}

// pidEntry is one process's entry: its pid, 0 for an entry of no process, and the place of the entry after it.
type pidEntry struct {
	pid  int
	next int64
}

// distanceOf is the one distance from pid to place that all entries show, constant false where they show none.
func distanceOf(entries []pidEntry) (distance int64, constant bool) {
	for index := 1; index < len(entries); index++ {
		before, one := entries[index-1], entries[index]
		if before.pid == 0 || one.pid == 0 {
			continue
		}
		here := before.next - int64(one.pid)
		if constant && here != distance {
			return 0, false
		}
		distance, constant = here, true
	}
	return distance, constant
}

// readEntries is the entries of directory from place on, up to the one that holds last or a later pid.
func readEntries(directory *os.File, place int64, last int) ([]pidEntry, error) {
	if _, err := directory.Seek(place, 0); err != nil {
		return nil, err
	}
	var entries []pidEntry
	buffer := make([]byte, 4096)
	for {
		count, err := unix.ReadDirent(int(directory.Fd()), buffer)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", directory.Name(), err)
		}
		if count == 0 {
			return entries, nil
		}
		some, err := parseEntries(buffer[:count])
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", directory.Name(), err)
		}
		entries = append(entries, some...)
		if len(some) > 0 && some[len(some)-1].pid >= last {
			return entries, nil
		}
	}
}

// parseEntries reads what getdents64 filled in: inode, place of the next entry, length, type, name.
func parseEntries(filled []byte) ([]pidEntry, error) {
	const header = 19
	var entries []pidEntry
	for len(filled) > 0 {
		length := 0
		if len(filled) >= header {
			length = int(binary.NativeEndian.Uint16(filled[16:]))
		}
		if length < header || length > len(filled) {
			return nil, errors.New("an entry is cut short")
		}
		name, _, _ := bytes.Cut(filled[header:length], []byte{0})
		pid, err := strconv.Atoi(string(name))
		if err != nil {
			pid = 0 // "self", "meminfo": no process
		}
		entries = append(entries, pidEntry{pid, int64(binary.NativeEndian.Uint64(filled[8:]))})
		filled = filled[length:]
	}
	return entries, nil
}
