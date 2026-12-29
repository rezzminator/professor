package hookentry

import (
	"errors"
	"fmt"
	"io/fs"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// foreignNativeReporter judges a hook whose engine is not its native seat's.
// One fired by an engine nested in the seat's own engine (a Codex the seat's
// Claude ran from its Bash tool, inheriting the pane's seat environment) is no
// report of that seat: nested is true, and the caller delivers and logs
// nothing. Any other mismatch, or one whose ancestry cannot be read, is an error.
func (reporter *herdrReporter) foreignNativeReporter(proc gather.ProcFS, seat fleetdb.Seat) (nested bool, err error) {
	if seat.Engine == string(reporter.options.engine) {
		return false, nil
	}
	mismatch := fmt.Errorf(
		"native seat %s engine %s does not match reporter %s",
		seat.SeatID,
		seat.Engine,
		reporter.options.engine,
	)
	nested, err = herdrNestedReporter(proc, reporter.deps.getpid(), seat, reporter.options.engine)
	if err != nil {
		return false, fmt.Errorf("%w; nesting unproved: %w", mismatch, err)
	}
	if !nested {
		return false, mismatch
	}
	return true, nil
}

// herdrNestedReporter reports whether pid, a hook of the reporter engine, runs
// under a reporter-engine process that runs under the seat's engine process,
// itself under the seat's supervisor: the same kernel ancestry (herdrAncestry)
// nativeReporterSeat found the seat in. A chain that does not reach the
// supervisor, or an ancestor whose command line cannot be read, is an error.
func herdrNestedReporter(proc gather.ProcFS, pid int, seat fleetdb.Seat, reporter pfmengine.ID) (bool, error) {
	native := pfmengine.ID(seat.Engine)
	if _, err := pfmengine.Lookup(native); err != nil {
		return false, fmt.Errorf("seat %s: %w", seat.SeatID, err)
	}
	chain, err := herdrAncestry(proc, pid)
	if err != nil {
		return false, fmt.Errorf("reporter %w", err)
	}
	reporterSeen, nativeSeen := false, false
	for _, ancestor := range gather.ThroughCodexScreen(proc, chain) {
		if seat.SeatHostPID > 0 && ancestor == seat.SeatHostPID {
			return nativeSeen, nil
		}
		if nativeSeen {
			continue
		}
		argv, err := proc.Cmdline(ancestor)
		if err != nil {
			return false, fmt.Errorf("read reporter ancestor %d: %w", ancestor, err)
		}
		switch {
		case pfmengine.MatchCommand(reporter, argv, reporter == pfmengine.Claude):
			reporterSeen = true
		case reporterSeen && pfmengine.MatchCommand(native, argv, native == pfmengine.Claude):
			nativeSeen = true
		}
	}
	return false, fmt.Errorf("reporter ancestry does not reach seat %s supervisor %d", seat.SeatID, seat.SeatHostPID)
}

// herdrAncestry is pid and its ancestors, nearest first, the chain
// gather.HerdrChatSeat looks for a chat's supervisor in. An ancestor that
// exited ends it; one that cannot be read is an error, and so is a cycle.
func herdrAncestry(proc gather.ProcFS, pid int) ([]int, error) {
	var chain []int
	seen := map[int]bool{}
	for depth := 0; pid > 1 && depth < herdrMaxProcessDepth; depth++ {
		if seen[pid] {
			return nil, fmt.Errorf("ancestry cycle at %d", pid)
		}
		seen[pid] = true
		chain = append(chain, pid)
		stat, err := proc.Stat(pid)
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("ancestor %d: %w", pid, err)
		}
		pid = stat.ParentPID
	}
	return chain, nil
}
