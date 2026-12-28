package gather

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

const nativeHerdrBackend = "herdr"

// HerdrSeat is a durable native seat and its visible probe failure, if any.
type HerdrSeat struct {
	CWD  string
	Seat fleetdb.Seat
	// Continued is the newest segment of the seat's Claude chat when Claude
	// Code continued it under another session id; the seat keeps its launch
	// id. Set by the fleet's continuation pass, empty otherwise.
	Continued string
	// TranscriptUnread marks a seat whose transcript or rollout the fleet's
	// store read failed (fleet.ComposeNative): its record is unknown, never
	// absent, so a dead seat keeps its resume row. False otherwise.
	TranscriptUnread bool
	Err              error
	snapshot         *herdrListing
	directories      map[string]string
}

// ErrHerdrProofPersistence marks proved metadata that could not be persisted.
// A caller may reopen writable state and repeat the entire proof.
var ErrHerdrProofPersistence = errors.New("persist native ownership proof")

// ProveHerdrSeat returns the canonical owned pane and true, or false only after
// positive saved-supervisor death. Unknown evidence always returns an error.
// It learns legacy metadata only from the exact seat-host beneath shell_pid.
func ProveHerdrSeat(
	ctx context.Context,
	db *fleetdb.Store,
	proc ProcFS,
	seat fleetdb.Seat,
) (fleetdb.Seat, bool, error) {
	return proveHerdrSeatSnapshot(ctx, db, proc, seat, nil, false)
}

func proveHerdrSeatSnapshot(
	ctx context.Context,
	db *fleetdb.Store,
	proc ProcFS,
	seat fleetdb.Seat,
	snapshot *herdrListing,
	observe bool,
) (fleetdb.Seat, bool, error) {
	current, readErr := currentHerdrSeat(ctx, db, seat)
	if readErr != nil {
		return seat, false, readErr
	}
	if snapshot != nil && current.HerdrSocket != seat.HerdrSocket {
		return seat, false, fmt.Errorf("seat %s snapshot socket changed during proof", seat.SeatID)
	}
	seat = current
	if seat.Backend != nativeHerdrBackend || seat.SeatID == "" {
		return seat, false, fmt.Errorf("native proof: invalid seat identity")
	}
	if seat.SeatHostPID > 0 && seat.SeatHostStart > 0 {
		dead, err := HerdrHostDead(proc, seat)
		if err != nil {
			return seat, false, err
		}
		if dead {
			return seat, false, nil
		}
	}
	var panes []herdr.Pane
	var err error
	if snapshot != nil {
		panes, err = snapshot.panes, snapshot.unproven
	} else {
		body, listErr := herdr.SeatRequest(ctx, seat.HerdrSocket, "pane.list", struct{}{})
		if listErr != nil {
			if err = unlistedHerdrSeat(ctx, proc, seat, listErr); err == nil {
				return seat, false, nil
			}
			return seat, false, fmt.Errorf("prove seat %s pane.list: %w", seat.SeatID, err)
		}
		panes, err = decodeHerdrPanes(body)
	}
	if err != nil {
		return seat, false, fmt.Errorf("prove seat %s ownership: %w", seat.SeatID, err)
	}
	candidate, err := herdrSeatPane(seat, panes)
	if err != nil {
		return seat, false, err
	}
	if candidate == nil {
		if seat.SeatHostPID == 0 {
			if err := herdrReservationErr(seat); err != nil {
				return seat, false, err
			}
			// A shared snapshot may predate the pane: only the proof's own listing is judged as is.
			var retired bool
			if snapshot != nil {
				retired, err = HerdrSeatRetired(ctx, proc, seat)
			} else {
				retired, err = herdrPaneRetired(ctx, proc, seat, panes)
			}
			if err != nil {
				return seat, false, err
			}
			if retired {
				return seat, false, nil
			}
		}
		return seat, false, fmt.Errorf("seat %s ownership unproved: %w", seat.SeatID, ErrHerdrPaneAbsent)
	}
	body, err := herdr.SeatRequest(
		ctx,
		seat.HerdrSocket,
		"pane.process_info",
		map[string]string{"pane_id": candidate.PaneID},
	)
	if err != nil {
		return seat, false, fmt.Errorf("prove seat %s shell: %w", seat.SeatID, err)
	}
	processes, err := herdr.ParsePaneProcesses(body)
	if err != nil {
		return seat, false, fmt.Errorf("seat %s ownership shell identity unavailable: %w", seat.SeatID, err)
	}
	if processes.Pane != candidate.PaneID || processes.Shell <= 1 {
		return seat, false, herdrShellGone(proc, seat, processes.Pane == candidate.PaneID)
	}
	pid := seat.SeatHostPID
	if pid == 0 {
		pids, err := proc.PIDs()
		if err != nil {
			return seat, false, fmt.Errorf("enumerate seat hosts: %w", err)
		}
		for _, possible := range pids {
			member, err := belowHerdrShell(proc, possible, processes.Shell)
			if err != nil {
				return seat, false, err
			}
			if !member {
				continue
			}
			argv, err := proc.Cmdline(possible)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return seat, false, fmt.Errorf("read candidate seat host %d: %w", possible, err)
			}
			if HerdrSupervisorArgv(argv, seat.SeatID) {
				if pid != 0 {
					return seat, false, fmt.Errorf("seat %s has multiple supervisors", seat.SeatID)
				}
				pid = possible
			}
		}
	}
	if pid == 0 {
		return seat, false, herdrSupervisorUnproved(seat)
	}

	argvRole, roleErr := proc.Cmdline(pid)
	if roleErr != nil {
		return seat, false, fmt.Errorf("read supervisor role: %w", roleErr)
	}
	if legacyHerdrLauncher(argvRole) {
		seats, listErr := db.Seats(ctx)
		if listErr != nil {
			return seat, false, fmt.Errorf("map legacy supervisor: %w", listErr)
		}
		for index := range seats {
			other := &seats[index]
			if other.SeatID != seat.SeatID && other.Backend == nativeHerdrBackend &&
				other.HerdrSocket == seat.HerdrSocket &&
				(other.HerdrPane == candidate.PaneID || (other.HerdrTerminalID != "" && other.HerdrTerminalID == candidate.TerminalID)) {
				if other.State != "live" {
					if other.SeatHostPID == 0 {
						continue
					}
					dead, err := HerdrHostDead(proc, *other)
					if err != nil {
						return seat, false, fmt.Errorf("prove historical seat %s retired: %w", other.SeatID, err)
					}
					if dead {
						continue
					}
				}
				return seat, false, fmt.Errorf("legacy supervisor maps to multiple seats")
			}
		}
	}
	verified := seat
	if err := StampHerdrHost(proc, &verified, pid); err != nil {
		return seat, false, err
	}
	argv, err := proc.Cmdline(pid)
	if err != nil {
		return seat, false, fmt.Errorf("read seat host %d argv: %w", pid, err)
	}
	if !HerdrSupervisorArgv(argv, seat.SeatID) {
		return seat, false, fmt.Errorf("seat %s supervisor argv mismatch", seat.SeatID)
	}
	member, err := belowHerdrShell(proc, pid, processes.Shell)
	if err != nil {
		return seat, false, err
	}
	if !member {
		return seat, false, fmt.Errorf("seat %s supervisor is outside pane process tree", seat.SeatID)
	}
	next := seat
	if err := StampHerdrHost(proc, &next, pid); err != nil {
		return seat, false, err
	}
	if next.SeatHostStart != verified.SeatHostStart || next.SeatHostBirth != verified.SeatHostBirth {
		return seat, false, fmt.Errorf("seat %s supervisor birth changed during proof", seat.SeatID)
	}
	if seat.SeatHostPID > 0 && (next.SeatHostStart != seat.SeatHostStart ||
		(seat.SeatHostBirth > 0 && next.SeatHostBirth != seat.SeatHostBirth)) {
		return seat, false, fmt.Errorf("seat %s saved supervisor birth changed during proof", seat.SeatID)
	}
	next.HerdrTerminalID = candidate.TerminalID
	next.HerdrPane = candidate.PaneID
	next.HerdrWorkspace = candidate.WorkspaceID
	if next != seat && !observe {
		if err := db.UpdateSeat(ctx, seat, next); err != nil {
			return seat, false, herdrProofWriteRefused(ctx, db, seat, err)
		}
	}
	// UpdateSeat composes independent metadata changes. Return the stored row,
	// not the pre-update candidate, and revalidate intent after moves as well.
	latest, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		return seat, false, fmt.Errorf("recheck proved seat %s: %w", seat.SeatID, err)
	}
	expected := next
	if observe {
		expected = seat
	}
	if !found {
		return seat, false, fmt.Errorf("seat %s %w", seat.SeatID, ErrHerdrSeatGone)
	}
	if latest.SeatID != expected.SeatID ||
		latest.Engine != expected.Engine ||
		latest.Backend != expected.Backend ||
		latest.HerdrSocket != expected.HerdrSocket ||
		latest.HerdrPane != expected.HerdrPane ||
		latest.HerdrWorkspace != expected.HerdrWorkspace ||
		latest.HerdrTerminalID != expected.HerdrTerminalID ||
		latest.SeatHostPID != expected.SeatHostPID ||
		latest.SeatHostStart != expected.SeatHostStart ||
		latest.SeatHostBirth != expected.SeatHostBirth ||
		latest.EndPending != expected.EndPending {
		return seat, false, fmt.Errorf("seat %s ownership changed during proof", seat.SeatID)
	}
	if observe {
		latest.HerdrPane = next.HerdrPane
		latest.HerdrWorkspace = next.HerdrWorkspace
		latest.HerdrTerminalID = next.HerdrTerminalID
		latest.SeatHostPID = next.SeatHostPID
		latest.SeatHostStart = next.SeatHostStart
		latest.SeatHostBirth = next.SeatHostBirth
	}
	return latest, true, nil
}

// HerdrHostDead positively identifies the disappearance of the saved host, not
// the absence of foreground engine evidence. A reused PID is the old host's death.
func HerdrHostDead(proc ProcFS, seat fleetdb.Seat) (bool, error) {
	if seat.SeatHostPID <= 0 || seat.SeatHostStart == 0 {
		return false, fmt.Errorf("seat %s has no saved supervisor birth", seat.SeatID)
	}
	stat, err := proc.Stat(seat.SeatHostPID)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read seat %s supervisor birth: %w", seat.SeatID, err)
	}
	if stat.StartTime != seat.SeatHostStart {
		return true, nil
	}
	if seat.SeatHostBirth > 0 {
		birther, ok := proc.(ProcBirth)
		if !ok {
			return false, fmt.Errorf("seat %s supervisor wall birth unavailable", seat.SeatID)
		}
		birth, err := birther.Birth(seat.SeatHostPID)
		if err != nil {
			return false, fmt.Errorf("read supervisor wall birth: %w", err)
		}
		if birth != seat.SeatHostBirth {
			return true, nil
		}
	}
	return false, nil
}

// StampHerdrHost records the kernel birth of a supervisor at its trusted bind.
// It does not itself authorize a pane mutation.
func StampHerdrHost(proc ProcFS, seat *fleetdb.Seat, pid int) error {
	stat, err := proc.Stat(pid)
	if err != nil {
		return fmt.Errorf("stamp seat host %d: %w", pid, err)
	}
	if stat.StartTime == 0 {
		return fmt.Errorf("stamp seat host %d: missing kernel birth", pid)
	}
	seat.SeatHostPID = pid
	seat.SeatHostStart = stat.StartTime
	seat.SeatHostBirth = 0
	if birther, ok := proc.(ProcBirth); ok {
		birth, err := birther.Birth(pid)
		if err != nil {
			return fmt.Errorf("stamp seat host wall birth: %w", err)
		}
		seat.SeatHostBirth = birth
	}
	return nil
}

// Older native launches supervised in-process; their generated seat id is not argv.
func exactSeatHost(argv []string, id string) bool {
	seat, found := SeatHostID(argv)
	return found && seat == id
}

// SeatHostID is the Herdr seat a seat-host's command line hosts, found false for any other program's.
func SeatHostID(argv []string) (id string, found bool) {
	if len(argv) < 4 || filepath.Base(argv[0]) != "pfm" && filepath.Base(argv[0]) != "pfm.dev" {
		return "", false
	}
	args := argv[1:]
	if len(args) >= 2 && args[0] == "--config" {
		args = args[2:]
	}
	if len(args) != 3 || args[0] != "internal" || args[1] != "seat-host" {
		return "", false
	}
	return args[2], true
}

func belowHerdrShell(proc ProcFS, pid, shell int) (member bool, _ error) {
	failed, err := walkLineage(proc, pid, func(_, at int) bool {
		member = at == shell
		return member
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("read supervisor ancestry %d: %w", failed, err)
	}
	return member, nil
}

func legacyHerdrLauncher(argv []string) bool {
	if len(argv) < 3 {
		return false
	}
	name := filepath.Base(argv[0])
	if name != "pfm" && name != "pfm.dev" {
		return false
	}
	args := argv[1:]
	if len(args) >= 2 && args[0] == "--config" {
		args = args[2:]
	}
	return len(args) >= 2 && args[0] == "internal" && args[1] == "launch"
}

// HerdrSupervisorAbsent proves only completed process absence, not pane ownership.
// Explicit restore additionally requires authority over its current caller pane.
func HerdrSupervisorAbsent(proc ProcFS, seat fleetdb.Seat) (bool, error) {
	pids, err := proc.PIDs()
	if err != nil {
		return false, fmt.Errorf("seat %s supervisor absence unproved: %w", seat.SeatID, err)
	}
	for _, pid := range pids {
		argv, err := proc.Cmdline(pid)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			// Protected argv is non-matching only with independent foreign-uid
			// evidence. Same-uid unreadability is still unknown, never absence.
			if identities, ok := proc.(ProcIdentity); ok {
				identity, identityErr := identities.ProcessIdentity(pid)
				if errors.Is(identityErr, fs.ErrNotExist) {
					continue
				}
				if identityErr == nil && identity.EffectiveUID != uint32(os.Geteuid()) {
					continue
				}
				err = errors.Join(err, identityErr)
			}
			return false, fmt.Errorf("seat %s supervisor absence unproved: %w", seat.SeatID, err)
		}
		if exactSeatHost(argv, seat.SeatID) {
			return false, nil
		}
		if !legacyHerdrLauncher(argv) {
			continue
		}
		env, err := proc.Environ(pid)
		if err != nil {
			return false, fmt.Errorf("seat %s supervisor absence unproved: %w", seat.SeatID, err)
		}
		if env[herdr.EnvSocket] == seat.HerdrSocket &&
			(env[herdr.EnvPane] == seat.HerdrPane || env[herdr.EnvPane] == "") {
			return false, nil
		}
	}
	return true, nil
}

// HerdrSupervisorArgv locates candidates only; ProveHerdrSeat supplies the authority.
func HerdrSupervisorArgv(argv []string, id string) bool {
	return exactSeatHost(argv, id) || legacyHerdrLauncher(argv)
}

// HerdrChatSeat is the one rule every door follows to find the Herdr pane a
// process's chat lives in: the durable native seat on socket whose saved
// supervisor is one of chain (the process and its ancestors, nearest first).
// A Herdr pane move gives the pane a new id and rewrites the seat, never the
// HERDR_PANE_ID the chat's processes inherited: the seat's HerdrPane and
// HerdrWorkspace are the chat's current address, envPane only the pane's birth
// id. A legacy seat (no saved supervisor; pfm never moves one) is found by
// envPane and the supervisor argv of an ancestor. An ancestor that exited is no
// supervisor, nor one born after the seat's saved supervisor (a reused pid);
// one whose argv or birth cannot be read is an error, never "no seat".
func HerdrChatSeat(
	seats []fleetdb.Seat,
	proc ProcFS,
	socket, envPane string,
	chain []int,
) (fleetdb.Seat, bool, error) {
	for _, pid := range ThroughCodexScreen(proc, chain) {
		for i := range seats {
			seat := &seats[i]
			if seat.Backend != nativeHerdrBackend || seat.HerdrSocket != socket {
				continue
			}
			if seat.SeatHostPID > 0 && seat.SeatHostPID == pid {
				if seat.SeatHostStart == 0 {
					return *seat, true, nil
				}
				// An ended chat's seat keeps its supervisor pid: a reused pid is not its host.
				dead, err := HerdrHostDead(proc, *seat)
				if err != nil {
					return fleetdb.Seat{}, false, err
				}
				if !dead {
					return *seat, true, nil
				}
				continue
			}
			if seat.SeatHostPID != 0 || seat.HerdrPane != envPane {
				continue
			}
			argv, err := proc.Cmdline(pid)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return fleetdb.Seat{}, false, fmt.Errorf("read legacy supervisor candidate %d: %w", pid, err)
			}
			// This only locates a legacy candidate; ProveHerdrSeat validates full argv.
			if HerdrSupervisorArgv(argv, seat.SeatID) {
				return *seat, true, nil
			}
		}
	}
	return fleetdb.Seat{}, false, nil
}

// HerdrChatPane is HerdrChatSeat over the seats of state, which may be nil or
// absent (no pfm state yet: no seat): the pane to address and whether a seat
// named it. With no seat it is envPane. A seat table that cannot be read is an
// error, never envPane.
func HerdrChatPane(
	ctx context.Context,
	state *fleetdb.Store,
	proc ProcFS,
	socket, envPane string,
	chain []int,
) (pane string, seat fleetdb.Seat, found bool, err error) {
	if state == nil || errors.Is(state.Degraded(), fleetdb.ErrAbsent) {
		return envPane, fleetdb.Seat{}, false, nil
	}
	if err := state.Degraded(); err != nil {
		return "", fleetdb.Seat{}, false, fmt.Errorf("read the chat's Herdr seat: %w", err)
	}
	seats, err := state.Seats(ctx)
	if err != nil {
		return "", fleetdb.Seat{}, false, fmt.Errorf("read the chat's Herdr seat: %w", err)
	}
	seat, found, err = HerdrChatSeat(seats, proc, socket, envPane, chain)
	if err != nil {
		return "", fleetdb.Seat{}, false, fmt.Errorf("find the chat's Herdr seat: %w", err)
	}
	if !found || seat.HerdrPane == "" {
		return envPane, seat, found, nil
	}
	return seat.HerdrPane, seat, true, nil
}
