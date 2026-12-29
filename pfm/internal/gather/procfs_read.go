package gather

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// readPID reads /proc/<pid>/<element>; a failed read goes through
// procReadError.
func (proc RealProcFS) readPID(pid int, element string) ([]byte, error) {
	content, err := os.ReadFile(proc.path(pid, element))
	if err != nil {
		return nil, procReadError(err)
	}
	return content, nil
}

// procReadError keeps ESRCH, the kernel's answer to a read of a process that
// exited between the open and the read, and adds fs.ErrNotExist: callers test
// that sentinel for a gone process, as they do when the open itself misses.
func procReadError(err error) error {
	if errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("%w: %w", err, fs.ErrNotExist)
	}
	return err
}

// Stat reads parent pid and kernel start ticks from /proc/<pid>/stat.
func (proc RealProcFS) Stat(pid int) (ProcStat, error) {
	command, fields, err := proc.statFields(pid)
	if err != nil {
		return ProcStat{}, err
	}
	if len(fields) <= 19 {
		return ProcStat{}, fmt.Errorf("short proc stat for pid %d", pid)
	}
	parentPID, err := strconv.Atoi(fields[1])
	if err != nil {
		return ProcStat{}, fmt.Errorf("parse parent pid for %d: %w", pid, err)
	}
	startTime, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return ProcStat{}, fmt.Errorf("parse start time for %d: %w", pid, err)
	}
	stat := ProcStat{ParentPID: parentPID, StartTime: startTime}
	// The start of the code, of the stack and of the arguments, and the end of the environment.
	if len(fields) > 48 && fields[0] != "Z" && fields[25] != "0" {
		stat.Image = strings.Join([]string{fields[23], fields[25], fields[45], fields[48], command}, " ")
	}
	return stat, nil
}

// statFields are /proc/<pid>/stat's command name and the fields after it, state first.
func (proc RealProcFS) statFields(pid int) (command string, fields []string, err error) {
	content, err := proc.readPID(pid, "stat")
	if err != nil {
		return "", nil, err
	}
	text := string(content)
	closeParen := strings.LastIndex(text, ") ")
	if closeParen < 0 {
		return "", nil, fmt.Errorf("malformed proc stat for pid %d", pid)
	}
	_, command, _ = strings.Cut(text[:closeParen], "(")
	return command, strings.Fields(text[closeParen+2:]), nil
}
