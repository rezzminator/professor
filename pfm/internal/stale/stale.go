// Package stale finds, and sweeps, pfm processes still executing a binary an
// install has since replaced. Replacing ~/.local/bin/pfm renames a new file
// over the path; a process already running keeps the old image, so a days-old
// picker keeps yesterday's behaviour while the
// binary on disk is today's. A process is stale when the file it executes is
// not the file now at the binary's path — compared by device and inode, which
// Linux reads from /proc/<pid>/exe and macOS from lsof, through
// gather.ProcImage. This is the ONE implementation; `make stale` and `make
// sweep-stale` reach it as `pfm internal stale [--sweep]`.
package stale

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Process is one pfm process running a replaced binary.
type Process struct {
	PID     int
	Command string
	// ChatServer is true for a chat's stdio MCP server of a pfm that still had
	// one: no install can start it again, so it runs until its chat ends.
	ChatServer bool
}

// Scan is one pass over the process table: the stale processes, and every
// live pfm process whose image could not be read — named, because "could not
// look" must never pass as "fresh".
type Scan struct {
	Stale      []Process
	Unreadable []string
}

// Find lists the pfm processes whose executable is not the file at binary.
// A pfm process is one whose argv[0] names a file called pfm, the name
// `pgrep -x pfm` matched; a process that exits mid-scan is skipped, not
// reported.
func Find(table gather.ProcFS, binary string, probe gather.Probe) (Scan, error) {
	images, ok := table.(gather.ProcImage)
	if !ok {
		return Scan{}, errors.New(
			"this process table cannot read which file a process executes, so stale processes cannot be told from fresh ones",
		)
	}
	current, err := gather.FileIDOf(binary)
	if err != nil {
		return Scan{}, fmt.Errorf("identify the installed binary %s: %w", binary, err)
	}
	pids, err := table.PIDs()
	if err != nil {
		return Scan{}, fmt.Errorf("list processes: %w", err)
	}
	var scan Scan
	for _, pid := range pids {
		if pid == os.Getpid() {
			continue
		}
		argv, err := table.Cmdline(pid)
		if err != nil || len(argv) == 0 || filepath.Base(argv[0]) != "pfm" {
			continue
		}
		command := strings.Join(argv, " ")
		image, err := images.Image(pid)
		if err != nil {
			if errors.Is(probe(pid), syscall.ESRCH) {
				continue
			}
			scan.Unreadable = append(scan.Unreadable, fmt.Sprintf("pid=%d  %s: %v", pid, clipCommand(command), err))
			continue
		}
		if image != current {
			scan.Stale = append(
				scan.Stale,
				Process{
					PID: pid, Command: clipCommand(command), ChatServer: chatServerCommand(argv),
				},
			)
		}
	}
	return scan, nil
}

// chatServerCommand reports whether argv is `pfm mcp serve --stdio --family chat`,
// under any --config.
func chatServerCommand(argv []string) bool {
	if len(argv) == 0 || filepath.Base(argv[0]) != "pfm" {
		return false
	}
	args := argv[1:]
	if len(args) >= 2 && args[0] == "--config" && strings.TrimSpace(args[1]) != "" {
		args = args[2:]
	} else if len(args) >= 1 && strings.HasPrefix(args[0], "--config=") &&
		strings.TrimSpace(strings.TrimPrefix(args[0], "--config=")) != "" {
		args = args[1:]
	}
	return (len(args) == 5 && slices.Equal(args[:4], []string{"mcp", "serve", "--stdio", "--family"}) && args[4] == "chat")
}

// SweepStaleProcesses TERMs every stale process this install launched, KILLs
// any still there after wait, then scans again and fails naming each survivor
// — readback, not trust. It sweeps only against this install's own binary, so
// another build (a worktree's, a test's) never reads the install's processes
// as stale, and every signal goes through the door: re-identified, still this
// install's, still running a replaced image.
func SweepStaleProcesses(
	door gather.Door,
	install gather.Install,
	binary string,
	probe gather.Probe,
	stdout io.Writer,
	wait time.Duration,
) error {
	if paths.PhysicalPath(binary) != paths.PhysicalPath(install.Binary) {
		return fmt.Errorf(
			"sweep refused: %s is not this install's pfm %s, and only the installed binary tells this install's stale processes",
			binary,
			install.Binary,
		)
	}
	sweep, err := planSweep(door.Procs, install, binary, probe)
	if err != nil {
		return err
	}
	for _, process := range sweep.kept {
		fmt.Fprintf(stdout, "sweep: KEEP pid=%d an old chat MCP server, which ends with its chat\n", process.PID)
	}
	for _, process := range sweep.foreign {
		fmt.Fprintf(stdout, "sweep: KEEP pid=%d another install's process  %s\n", process.PID, process.Command)
	}
	if len(sweep.targets) == 0 {
		fmt.Fprintln(stdout, "sweep: none — no obsolete pfm process runs a replaced binary")
		return nil
	}
	for _, process := range sweep.processes {
		fmt.Fprintf(stdout, "sweep: TERM pid=%d  %s\n", process.PID, process.Command)
	}
	results := door.StopAll(
		context.Background(),
		sweep.targets,
		gather.Escalation{Term: wait, Kill: wait, Poll: wait / 10},
	)
	var failures []string
	for index, result := range results {
		process := sweep.processes[index]
		switch {
		case result.Err != nil && errors.Is(result.Err, gather.ErrStillRunning):
			fmt.Fprintf(stdout, "sweep: KILL pid=%d (ignored TERM for %s)\n", process.PID, wait)
			failures = append(failures, fmt.Sprint(process.PID))
		case result.Err != nil:
			failures = append(failures, fmt.Sprintf("%d (%v)", process.PID, result.Err))
		case result.Stopped == gather.StoppedGone:
			fmt.Fprintf(stdout, "sweep: GONE pid=%d exited or was replaced before TERM; not signalled\n", process.PID)
		case result.Stopped == gather.StoppedChanged:
			fmt.Fprintf(stdout, "sweep: SKIP pid=%d changed before TERM; not signalled\n", process.PID)
		case result.Stopped == gather.StoppedKilled:
			fmt.Fprintf(stdout, "sweep: KILL pid=%d (ignored TERM for %s)\n", process.PID, wait)
		}
	}
	if len(failures) != 0 {
		return fmt.Errorf("SWEEP-INCOMPLETE: still running a replaced binary: %s", strings.Join(failures, " "))
	}
	left, err := planSweep(door.Procs, install, binary, probe)
	if err != nil {
		return fmt.Errorf("re-scan after signalling: %w", err)
	}
	if len(left.processes) != 0 {
		pids := make([]string, 0, len(left.processes))
		for _, process := range left.processes {
			pids = append(pids, fmt.Sprint(process.PID))
		}
		return fmt.Errorf("SWEEP-INCOMPLETE: still running a replaced binary: %s", strings.Join(pids, " "))
	}
	fmt.Fprintln(stdout, "sweep: done — no obsolete pfm process runs a replaced binary")
	return nil
}

// sweepPlan is one discovery pass: the identified targets (processes[i] is
// targets[i]), the old chat MCP servers kept, and the stale processes another
// install launched, kept too.
type sweepPlan struct {
	targets   []gather.Target
	processes []Process
	kept      []Process
	foreign   []Process
}

// planSweep scans for stale processes, keeps the old chat MCP servers, and
// captures each remaining one's identity. A process this install did not launch is
// kept; one that exits mid-pass is skipped; any other unreadable answer fails
// the pass before a signal is sent.
func planSweep(
	table gather.ProcFS,
	install gather.Install,
	binary string,
	probe gather.Probe,
) (sweepPlan, error) {
	current, err := gather.FileIDOf(binary)
	if err != nil {
		return sweepPlan{}, fmt.Errorf("identify the installed binary %s: %w", binary, err)
	}
	scan, err := Find(table, binary, probe)
	if err != nil {
		return sweepPlan{}, err
	}
	if len(scan.Unreadable) != 0 {
		return sweepPlan{}, fmt.Errorf(
			"could not read the executable of %d pfm process(es), so the sweep cannot vouch for them: %s",
			len(scan.Unreadable),
			strings.Join(scan.Unreadable, "; "),
		)
	}
	plan := sweepPlan{}
	check := staleCheck(table, install, current)
	for _, process := range scan.Stale {
		if process.ChatServer {
			plan.kept = append(plan.kept, process)
			continue
		}
		identity, err := gather.IdentifyProcess(table, process.PID)
		if gather.IsGone(err) {
			continue
		}
		if err != nil {
			return sweepPlan{}, fmt.Errorf("identify pid=%d %s: %w", process.PID, process.Command, err)
		}
		owned, err := installLaunched(table, install, identity)
		if err != nil {
			return sweepPlan{}, fmt.Errorf("tell whose pid=%d %s is: %w", process.PID, process.Command, err)
		}
		if !owned {
			plan.foreign = append(plan.foreign, process)
			continue
		}
		plan.targets = append(plan.targets, gather.Target{Identity: identity, Check: check})
		plan.processes = append(plan.processes, process)
	}
	return plan, nil
}

// installLaunched is the sweep's ownership match: the process is this
// install's (its mark, or no mark and this install's binary) and executed this
// install's binary path. A stale pfm of this install always did — the install
// renames each new build over that path — while a test or worktree build that
// inherited this install's mark from its shell runs from elsewhere.
func installLaunched(table gather.ProcFS, install gather.Install, live gather.Identity) (bool, error) {
	owned, err := install.Owns(table, live)
	if err != nil || !owned {
		return false, err
	}
	if live.Executable == "" {
		return false, fmt.Errorf("pid %d: the process table cannot read its executable path", live.PID)
	}
	return paths.PhysicalPath(live.Executable) == paths.PhysicalPath(install.Binary), nil
}

// staleCheck is what must still hold right before each signal: the live
// process is this install's and still runs an image other than current.
func staleCheck(table gather.ProcFS, install gather.Install, current gather.FileID) gather.Check {
	return func(live gather.Identity) (bool, error) {
		owned, err := installLaunched(table, install, live)
		if err != nil || !owned {
			return false, err
		}
		images, ok := table.(gather.ProcImage)
		if !ok {
			return false, errors.New("the process table cannot read which file a process executes")
		}
		image, err := images.Image(live.PID)
		if err != nil {
			return false, fmt.Errorf("read pid %d image: %w", live.PID, err)
		}
		return image != current, nil
	}
}

func clipCommand(command string) string {
	if runes := []rune(command); len(runes) > 70 {
		return string(runes[:70])
	}
	return command
}

// Run is `pfm internal stale [--sweep] [--binary PATH]` against the running
// kernel's process table; the installed binary defaults to the one this
// command itself was started from, and a sweep acts for this install only.
func Run(args []string, stdout, stderr io.Writer) int {
	binary, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal stale: locate the installed binary: %v\n", err)
		return 1
	}
	resolved, err := paths.Resolve()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal stale: %v\n", err)
		return 1
	}
	return runStale(
		args,
		stdout,
		stderr,
		gather.NewDoor(gather.NewProcFS(resolved.ProcRoot)),
		gather.InstallAt(resolved.Home),
		binary,
		gather.ProbeProcess,
	)
}

func runStale(
	args []string,
	stdout, stderr io.Writer,
	door gather.Door,
	install gather.Install,
	installed string,
	probe gather.Probe,
) int {
	flags := flag.NewFlagSet("internal stale", flag.ContinueOnError)
	flags.SetOutput(stderr)
	sweep := flags.Bool("sweep", false, "TERM, then KILL, every stale pfm process and prove none is left")
	binaryFlag := flags.String("binary", installed, "the installed pfm every process is compared against")
	flags.Usage = func() { fmt.Fprintln(stderr, "usage: pfm internal stale [--sweep] [--binary PATH]") }
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		if err == nil {
			flags.Usage()
		}
		return 2
	}
	binary := *binaryFlag
	if *sweep {
		if err := SweepStaleProcesses(door, install, binary, probe, stdout, 3*time.Second); err != nil {
			fmt.Fprintf(stderr, "pfm internal stale: %v\n", err)
			return 1
		}
		return 0
	}
	scan, err := Find(door.Procs, binary, probe)
	if err != nil {
		fmt.Fprintf(stderr, "STALE-UNKNOWN: %v\n", err)
		return 1
	}
	for _, process := range scan.Stale {
		fmt.Fprintf(stdout, "STALE pid=%d  %s\n", process.PID, process.Command)
	}
	for _, unreadable := range scan.Unreadable {
		fmt.Fprintf(stdout, "STALE-UNKNOWN %s\n", unreadable)
	}
	switch {
	case len(scan.Stale) == 0 && len(scan.Unreadable) == 0:
		fmt.Fprintln(stdout, "stale: none — every running pfm process uses the binary now on disk")
	case len(scan.Stale) != 0:
		fmt.Fprintf(stdout, "stale: %d process(es) above are running a REPLACED binary.\n", len(scan.Stale))
		fmt.Fprintln(
			stdout,
			"       They keep behaving like the old build and can write stale state over new fixes. Close them, or run: make sweep-stale",
		)
	}
	if len(scan.Unreadable) != 0 {
		return 1
	}
	return 0
}
