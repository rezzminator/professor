package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Cgroups reads and writes the Linux control groups (cgroup v2) and what the kernel weighs when one runs out of
// memory.
// Proc and Root are Linux-shaped trees a test hands in on either OS; "" is the kernel's own. macOS has
// neither, so every read there is fs.ErrNotExist.
type Cgroups struct {
	Proc string // the process table
	Root string // the control group tree
	// Write stands in for the write of a control file, which the kernel acts on: a test's kernel, a preview's
	// print. nil writes the file.
	Write func(path, text string) error
}

// ErrNoCgroups marks a host whose control groups are not cgroup v2.
var ErrNoCgroups = errors.New("no cgroup v2 on this host")

// Mounted is nil where the tree is cgroup v2, ErrNoCgroups where it is not there.
func (groups Cgroups) Mounted() error {
	_, err := os.Stat(groups.file("/", "cgroup.controllers"))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %w", ErrNoCgroups, err)
	}
	return err
}

func (groups Cgroups) file(group, name string) string {
	return filepath.Join(paths.CgroupRootOr(groups.Root), group, name)
}

func (groups Cgroups) proc() RealProcFS { return RealProcFS{Root: groups.Proc} }

// GroupOf is the control group pid runs in, as an absolute path within the tree.
func (groups Cgroups) GroupOf(pid int) (string, error) {
	content, err := groups.proc().readPID(pid, "cgroup")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(content), "\n") {
		if group, found := strings.CutPrefix(line, "0::"); found {
			return strings.TrimSuffix(group, " (deleted)"), nil
		}
	}
	return "", fmt.Errorf("pid %d: %w: %q", pid, ErrNoCgroups, content)
}

// Children names the control groups right under group.
func (groups Cgroups) Children(group string) ([]string, error) {
	entries, err := os.ReadDir(groups.file(group, ""))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

// Processes is the processes right in group, none of those in the groups below it.
func (groups Cgroups) Processes(group string) ([]int, error) {
	path := groups.file(group, "cgroup.procs")
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, line := range strings.Fields(string(content)) {
		pid, err := strconv.Atoi(line)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		pids = append(pids, pid)
	}
	return pids, nil
}

// MakeGroup makes group below one there is, or leaves it as it is.
func (groups Cgroups) MakeGroup(group string) error {
	err := os.Mkdir(groups.file(group, ""), 0o755)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

func (groups Cgroups) write(group, name, text string) error {
	path := groups.file(group, name)
	if groups.Write != nil {
		return groups.Write(path, text)
	}
	return writeControl(path, text)
}

func writeControl(path, text string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	return errors.Join(err, file.Close())
}

// Enter moves pid with all its threads into group. What it holds stays charged to the group it leaves. A
// process that has ended needs no move.
func (groups Cgroups) Enter(pid int, group string) error {
	err := groups.write(group, "cgroup.procs", strconv.Itoa(pid))
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// MemoryStatus is who a process is and the memory the kernel counts against it when it must kill one:
// resident, swapped and page tables, in bytes.
type MemoryStatus struct {
	ProcessIdentity
	Bytes uint64
}

// Status reads pid's MemoryStatus. A process the kernel has just let go of is fs.ErrNotExist.
func (groups Cgroups) Status(pid int) (MemoryStatus, error) {
	proc := groups.proc()
	content, err := proc.readPID(pid, "status")
	if err != nil {
		return MemoryStatus{}, err
	}
	path := proc.path(pid, "status")
	identity, threads, err := parseProcessStatus(pid, path, string(content))
	if err != nil {
		return MemoryStatus{}, err
	}
	if threads == 0 {
		return MemoryStatus{}, fmt.Errorf("read %s: no thread left: %w", path, fs.ErrNotExist)
	}
	status := MemoryStatus{ProcessIdentity: identity}
	for _, line := range strings.Split(string(content), "\n") {
		name, value, _ := strings.Cut(line, ":")
		if name != "VmRSS" && name != "VmSwap" && name != "VmPTE" {
			continue
		}
		kilobytes, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(value, " kB")), 10, 64)
		if err != nil {
			return MemoryStatus{}, fmt.Errorf("read %s of %s: %w", name, path, err)
		}
		status.Bytes += kilobytes * 1024
	}
	return status, nil
}

const oomScoreAdjFile = "oom_score_adj"

// OOMScoreAdj is what the kernel adds to pid's share of the memory, in thousandths, when it ranks whom to kill.
func (groups Cgroups) OOMScoreAdj(pid int) (int, error) {
	content, err := groups.proc().readPID(pid, oomScoreAdjFile)
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		return 0, fmt.Errorf("read pid %d %s: %w", pid, oomScoreAdjFile, err)
	}
	return value, nil
}

// SetOOMScoreAdj sets it. The kernel refuses a value under the one a privileged process last set.
func (groups Cgroups) SetOOMScoreAdj(pid, value int) error {
	return procReadError(writeControl(groups.proc().path(pid, oomScoreAdjFile), strconv.Itoa(value)))
}
