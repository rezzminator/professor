package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// WorkingDirectory is the folder a process works in. Deleted says it has no name any more; Path is then the one it
// had.
type WorkingDirectory struct {
	Path    string
	Deleted bool
}

// ProcWorkingDirectory is the optional ProcFS extension that reports the folder a process works in. Only Linux has
// one: what asks for it runs under systemd.
type ProcWorkingDirectory interface {
	WorkingDirectory(pid int) (WorkingDirectory, error)
}

// WorkingDirectory reads /proc/<pid>/cwd. The kernel marks a deleted folder in its name, which a living folder may
// bear too: that one still has a link.
func (proc RealProcFS) WorkingDirectory(pid int) (WorkingDirectory, error) {
	link := proc.path(pid, "cwd")
	name, err := os.Readlink(link)
	if err != nil {
		return WorkingDirectory{}, fmt.Errorf("read the working folder of pid %d: %w", pid, procReadError(err))
	}
	was, marked := strings.CutSuffix(name, " (deleted)")
	if !marked {
		return WorkingDirectory{Path: name}, nil
	}
	info, err := os.Stat(link)
	if errors.Is(err, fs.ErrNotExist) { // a jail's fixture link, which leads nowhere
		return WorkingDirectory{Path: was, Deleted: true}, nil
	}
	if err != nil {
		return WorkingDirectory{}, fmt.Errorf("read the working folder of pid %d: %w", pid, procReadError(err))
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 0 {
		return WorkingDirectory{Path: name}, nil
	}
	return WorkingDirectory{Path: was, Deleted: true}, nil
}
