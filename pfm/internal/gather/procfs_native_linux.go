//go:build linux

package gather

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

type linuxProcFS struct {
	RealProcFS
	// readStatus is how ProcessIdentity reads a status file (nil: os.ReadFile):
	// a test answers each look of its own.
	readStatus func(string) ([]byte, error)
}

// nativeProcFS returns the kernel's own process table. On Linux that is /proc,
// augmented with identity metadata that does not require protected argv.
func nativeProcFS() ProcFS { return linuxProcFS{RealProcFS: RealProcFS{}} }

// The host readers' native source on Linux is the same proc tree a jail
// fakes, read at the system root.
func nativeHostMemory() (Memory, error) { return readLinuxMemory(paths.SystemProcRoot()) }

func nativeHostCPU() (CPU, error) { return readLinuxCPU(paths.SystemProcRoot()) }

func nativeHostCPUPressure() (float64, error) { return readLinuxCPUPressure(paths.SystemProcRoot()) }

func nativeProcessCounters() (map[int]ProcessCounter, []string, error) {
	return readLinuxProcessCounters(paths.SystemProcRoot())
}

func nativeUnixSockets() ([]string, error) { return readLinuxUnixSockets(paths.SystemProcRoot()) }

// Started reads a process's start tick from /proc/<pid>/stat and places it on
// the wall clock through CLOCK_BOOTTIME, the clock the tick counts from: btime
// is whole seconds, too coarse to order a hook against an engine's own
// millisecond timestamps.
func (proc linuxProcFS) Started(pid int) (time.Time, error) {
	stat, err := proc.Stat(pid)
	if err != nil {
		return time.Time{}, err
	}
	var boot unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot); err != nil {
		return time.Time{}, fmt.Errorf("read the boot clock for pid %d's start: %w", pid, err)
	}
	now := clock.Real.Now()
	age := time.Duration(boot.Nano()) - time.Duration(stat.StartTime)*(time.Second/userHZ)
	return now.Add(-age), nil
}

// statusReads bounds how often ProcessIdentity looks again at a pid caught changing hands.
const statusReads = 100

// ProcessIdentity reads the short command name, effective uid and zombie state
// from status. A process with several threads shows state Z while it runs its
// next program (execve) and once its first thread has ended: it is dead only
// when no other thread is left. A thread count of 0 is a task the kernel has
// just let go of: the pid is with its successor, or with nobody, at the next
// read.
func (proc linuxProcFS) ProcessIdentity(pid int) (ProcessIdentity, error) {
	path := proc.path(pid, "status")
	read := proc.readStatus
	if read == nil {
		read = os.ReadFile
	}
	for range statusReads {
		content, err := read(path)
		if err != nil {
			return ProcessIdentity{}, fmt.Errorf("read process identity for pid %d from %s: %w", pid, path, err)
		}
		identity, threads, err := parseProcessStatus(pid, path, string(content))
		if err != nil || threads != 0 {
			return identity, err
		}
	}
	return ProcessIdentity{}, fmt.Errorf(
		"read process identity for pid %d from %s: no thread in %d reads", pid, path, statusReads)
}

// parseProcessStatus reads one status file's identity and thread count, -1 for
// a file with no Threads line.
func parseProcessStatus(pid int, path, content string) (ProcessIdentity, int, error) {
	var identity ProcessIdentity
	foundName := false
	foundUID := false
	ended := false
	threads := -1
	for _, line := range strings.Split(content, "\n") {
		if value, found := strings.CutPrefix(line, "State:"); found {
			fields := strings.Fields(value)
			ended = len(fields) > 0 && (fields[0] == "Z" || fields[0] == "X")
		}
		if value, found := strings.CutPrefix(line, "Threads:"); found {
			count, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse thread count for pid %d from %s: %w",
					pid,
					path,
					parseErr,
				)
			}
			threads = count
		}
		if value, found := strings.CutPrefix(line, "Name:"); found {
			identity.Command = strings.TrimSpace(value)
			foundName = identity.Command != ""
			continue
		}
		if value, found := strings.CutPrefix(line, "Uid:"); found {
			fields := strings.Fields(value)
			if len(fields) < 2 {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse effective uid for pid %d from %s: malformed Uid field",
					pid,
					path,
				)
			}
			effectiveUID, parseErr := strconv.ParseUint(fields[1], 10, 32)
			if parseErr != nil {
				return ProcessIdentity{}, 0, fmt.Errorf(
					"parse effective uid for pid %d from %s: %w",
					pid,
					path,
					parseErr,
				)
			}
			identity.EffectiveUID = uint32(effectiveUID)
			foundUID = true
		}
	}
	if !foundName {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Name field",
			pid,
			path,
		)
	}
	if !foundUID {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Uid field",
			pid,
			path,
		)
	}
	if ended && threads < 0 {
		return ProcessIdentity{}, 0, fmt.Errorf(
			"read process identity for pid %d from %s: missing Threads field",
			pid,
			path,
		)
	}
	identity.Zombie = ended && threads == 1
	return identity, threads, nil
}
