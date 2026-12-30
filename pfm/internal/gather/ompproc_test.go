package gather

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const (
	ompOne    = "0192e4a0-0000-7000-8000-000000000001"
	ompTwo    = "0192e4a0-0000-7000-8000-000000000002"
	ompSocket = "om-1789813424-3207648-22387"
	ompBirth  = 1_789_813_430
)

// fdError is a process table that cannot list descriptors.
type fdError struct{ *fakeProcFS }

func (fdError) FDLinks(int) ([]FDLink, error) { return nil, errors.New("denied") }

func ompFile(root, bucket, id string) string {
	return filepath.Join(root, "sessions", bucket, "2026-05-04T03-02-01-000Z_"+id+".jsonl")
}

// noteOMPTerminal writes the note omp keeps for ttys009, age after the process began.
func noteOMPTerminal(t *testing.T, root, session string, age time.Duration) {
	t.Helper()
	path := filepath.Join(root, "terminal-sessions", "ttys009")
	must(t, os.MkdirAll(filepath.Dir(path), 0o700),
		os.WriteFile(path, []byte("/work/orchard\n"+session+"\ncwdstat 1 2\n"), 0o600))
	at := time.Unix(ompBirth, 0).Add(age)
	must(t, os.Chtimes(path, at, at))
}

func ompPane() ProbePane {
	return ProbePane{
		Socket: ompSocket, SessionName: "s", PaneID: "%0", PID: 100, CurrentPath: "/work/orchard", TTY: "/dev/ttys009",
	}
}

func ompTable(argv []string, held ...string) *fakeProcFS {
	links := make([]FDLink, len(held))
	for index, path := range held {
		links[index] = FDLink{FD: index, Target: path}
	}
	return &fakeProcFS{processes: map[int]fakeProcess{
		100: {cmdline: []string{"-zsh"}, stat: ProcStat{ParentPID: 1}},
		101: {cmdline: argv, stat: ProcStat{ParentPID: 100}, fdLinks: links, birth: ompBirth},
	}}
}

// Only the omp whose chat is on the pane's screen is a seat: neither one of its
// workers, a turn one of its tools runs, a subcommand, nor omp off an om- socket.
func TestDetectOMPSeesOneChatPerPane(t *testing.T) {
	proc := ompTable([]string{"/opt/bin/omp"})
	add := func(pid, parent int, argv ...string) {
		proc.processes[pid] = fakeProcess{cmdline: argv, stat: ProcStat{ParentPID: parent}}
	}
	add(50, 101, "omp", "__omp_worker_daemon")
	add(51, 52, "omp", "a chat a tool started")
	add(52, 101, "/bin/sh")
	add(200, 1, "omp", "config")
	add(300, 1, "omp")
	panes := []ProbePane{
		ompPane(),
		{Socket: "om-1-2-3", PaneID: "%0", PID: 200},
		{Socket: "cc-1-2-3", PaneID: "%0", PID: 300},
	}
	seats, _, err := DetectOMP(proc, nil, panes, nil)
	must(t, err)
	if len(seats) != 1 || seats[0].PID != 101 {
		t.Fatalf("seats = %+v, want the chat of pid 101 alone", seats)
	}
}

// Descriptors that cannot be read warn, and never hide the chat.
func TestDetectOMPWarnsOfAnUnreadableProcess(t *testing.T) {
	seats, warnings, err := DetectOMP(fdError{ompTable([]string{"omp"})}, nil, []ProbePane{ompPane()}, nil)
	must(t, err)
	want := "omp chat in pane %0 on " + ompSocket + ": its session could not be read: read omp descriptors: denied"
	if len(seats) != 1 || seats[0].SessionID != "" || len(warnings) != 1 || warnings[0] != want {
		t.Fatalf("seats = %+v, warnings = %q; want an unnamed seat and %q", seats, warnings, want)
	}
	told := fdError{ompTable([]string{"omp", "--session-id", ompOne})}
	seats, warnings, err = DetectOMP(told, nil, []ProbePane{ompPane()}, nil)
	must(t, err)
	if len(seats) != 1 || seats[0].SessionID != ompOne || len(warnings) != 0 {
		t.Fatalf("seats = %+v, warnings = %q; want the arguments' session and no warning", seats, warnings)
	}
}
