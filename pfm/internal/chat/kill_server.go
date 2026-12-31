package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// endWorkerRunner runs the shell that starts the end worker; tests script it.
var endWorkerRunner deps.Runner = deps.RealRunner{}

// endWorkerBirth starts the command after it in the background of its shell, which then ends.
const endWorkerBirth = `[ -x "$1" ] || exit 126; "$@" &`

// startEndWorker starts argv, the end worker, and returns nil only once it runs where a closing pane cannot
// reach it. Herdr closes a pane by hanging up every process of its session. A worker forked by this process is
// one of them until it has a session of its own, and hung up before that it still reads as started. So a shell
// leading its own session forks the worker, which is then never in the pane's; a shell hung up says so by its exit.
func startEndWorker(argv []string, log *os.File) error {
	shell, err := obs.Runner(endWorkerRunner).Start(
		context.Background(),
		append([]string{"/bin/sh", "-c", endWorkerBirth, "sh"}, argv...),
		deps.StartOptions{Setsid: true, Env: herdr.StripReporter(os.Environ()), Stdout: log, Stderr: log},
	)
	if err == nil {
		err = shell.Wait()
	}
	if err != nil {
		return fmt.Errorf("start native end worker: %w", err)
	}
	return nil
}

// ScheduleHerdrEnd hands seat's retirement to a worker outside the pane session, then records the end. The
// worker comes first: this process runs in the pane being closed and Herdr may kill it at any step, so an end
// it recorded alone would have nobody to finish it. The worker waits at the conversation lock held here until
// the end is recorded, and refuses a seat with none (endHerdrSteps); such a seat stays a scan's to retire.
func ScheduleHerdrEnd(ctx context.Context, chat headless.Chat, runtime pfmconfig.Runtime) (returnErr error) {
	if err := refuseHandStarted(chat, "end"); err != nil {
		return err
	}
	identity := fleetdb.ConversationIdentity(chat.ID, chat.SeatID)
	unlock, err := fleetdb.LockSeat(ctx, runtime.Paths, identity)
	if err != nil {
		return fmt.Errorf("lock native end: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, unlock()) }()
	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	seat, found, err := db.Seat(ctx, chat.SeatID)
	if err != nil {
		return fmt.Errorf("read native end intent: %w", err)
	}
	if !found || seat.Backend != spawn.BackendHerdr || seat.SessionID != chat.ID {
		return fmt.Errorf("native end target %s no longer matches its durable seat", chat.SeatID)
	}
	if filepath.Base(seat.SeatID) != seat.SeatID || strings.ContainsRune(seat.SeatID, '\\') {
		return fmt.Errorf("invalid native end seat id %q", seat.SeatID)
	}
	seat, err = proveNativeEnd(ctx, db, seat, runtime.Paths)
	if err != nil {
		return err
	}

	image, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve native end worker image: %w", err)
	}
	log, err := openEndWorkerLog(runtime.Paths.SIDDir, paths.SIDEndLogPrefix+seat.SeatID+".log")
	if err != nil {
		return fmt.Errorf("open end worker log: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, log.Close()) }()
	argv := []string{image}
	if runtime.Config.Path != "" {
		argv = append(argv, "--config", runtime.Config.Path)
	}
	argv = append(argv, "chat", "end", "--native-end-worker", seat.SeatID)
	if err := startEndWorker(argv, log); err != nil {
		return err
	}
	if err := db.UpdateSeat(ctx, seat, endRecorded(seat)); err != nil {
		return fmt.Errorf("persist native end intent: %w", err)
	}
	return nil
}

// endRecorded is seat with its end in flight from now on: a scan leaves it to that end for a grace
// (gather's herdrEndGrace), then retires a seat whose end nobody finished.
func endRecorded(seat fleetdb.Seat) fleetdb.Seat {
	seat.EndPending, seat.UpdatedAt = true, clock.Real.Now().Unix()
	return seat
}

// EndNativeWorker consumes only an exact durable seat id, never ambient pane identity, and writes each
// step it takes to steps.
func EndNativeWorker(ctx context.Context, id string, values paths.Values, steps io.Writer) error {
	db := fleetdb.OpenSharedState(ctx, values)
	seat, found, err := db.Seat(ctx, id)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		err = fmt.Errorf("read end worker seat: %w", errors.Join(err, closeErr))
		endStep(steps, "failed: %v", err)
		return err
	}
	if !found {
		endStep(steps, "seat %s not found: nothing to end", id)
		return nil
	}
	return endHerdrSteps(
		ctx,
		headless.Chat{Backend: seat.Backend, SeatID: id, ID: seat.SessionID},
		values,
		steps,
	)
}

// endStep writes one timestamped line of the end worker's progress; the worker
// points steps at its end-{seat}.log, so the log is never empty after a run.
func endStep(steps io.Writer, format string, args ...any) {
	fmt.Fprintf(
		steps,
		"%s pfm chat end worker: %s\n",
		clock.Real.Now().UTC().Format(time.RFC3339),
		fmt.Sprintf(format, args...),
	)
}

// endHerdrSteps finishes a recorded end: it closes only a proved canonical owner, retires only after the
// close, and writes each step it takes, and the error it returns, to steps. The recorded end is read under the
// conversation's lock, which ScheduleHerdrEnd holds until it has recorded it.
func endHerdrSteps(
	ctx context.Context, chat headless.Chat, values paths.Values, steps io.Writer,
) (returnErr error) {
	defer func() {
		if returnErr != nil {
			endStep(steps, "failed: %v", returnErr)
		}
	}()
	identity := fleetdb.ConversationIdentity(chat.ID, chat.SeatID)
	unlock, err := fleetdb.LockSeat(ctx, values, identity)
	if err != nil {
		return fmt.Errorf("lock end worker: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, unlock()) }()
	state := fleetdb.OpenSharedState(ctx, values)
	defer func() { returnErr = errors.Join(returnErr, state.Close()) }()
	seat, found, err := state.Seat(ctx, chat.SeatID)
	if err != nil {
		return fmt.Errorf("read end seat %s: %w", chat.SeatID, err)
	}
	if !found {
		endStep(steps, "seat %s not found: nothing to end", chat.SeatID)
		return nil
	}
	endStep(steps, "seat read: %s pane %s", seat.SeatID, seat.HerdrPane)
	if seat.Backend != spawn.BackendHerdr || seat.SessionID != chat.ID {
		return fmt.Errorf("native end target %s no longer matches its durable seat", chat.SeatID)
	}
	if !seat.EndPending {
		return fmt.Errorf("seat %s has no pending end intent", seat.SeatID)
	}
	seat, owned, proofErr := gather.ProveHerdrSeat(ctx, state, gather.NewProcFS(values.ProcRoot), seat)
	if proofErr != nil || !owned {
		endStep(steps, "owner unproved (pending end): confirming the terminal is gone")
		absent, err := awaitTerminalAbsent(ctx, seat, values)
		if err != nil || !absent {
			return fmt.Errorf(
				"reconcile pending end %s: %w",
				seat.SeatID,
				errors.Join(proofErr, err, errors.New("terminal disappearance unconfirmed")),
			)
		}
		endStep(steps, "terminal absent confirmed")
	} else {
		endStep(steps, "owner proved")
		// Stamped again: the grace covers this close, however late the worker got here.
		before := seat
		seat = endRecorded(seat)
		if err := state.UpdateSeat(ctx, before, seat); err != nil {
			return fmt.Errorf("record end intent: %w", err)
		}
		endStep(steps, "pane.close sending: %s", seat.HerdrPane)
		body, err := herdr.SeatRequest(
			ctx,
			seat.HerdrSocket,
			"pane.close",
			map[string]string{nativePaneIDKey: seat.HerdrPane},
		)
		if err == nil {
			// An ack pfm cannot read is a failed close: whether the pane went is
			// then confirmed from Herdr's terminal list, as after a refused close.
			var ack struct {
				Type string `json:"type"`
				Pane string `json:"pane_id"`
			}
			if decodeErr := json.Unmarshal(body, &ack); decodeErr != nil {
				err = fmt.Errorf("decode Herdr pane close: %w", decodeErr)
			} else if ack.Type != "ok" && (ack.Type != "pane_closed" || ack.Pane != seat.HerdrPane) {
				err = fmt.Errorf("unexpected Herdr pane close acknowledgement: %s", body)
			}
		}
		if err != nil {
			endStep(steps, "pane.close failed: %v", err)
			absent, confirmErr := awaitTerminalAbsent(ctx, seat, values)
			if confirmErr != nil || !absent {
				return fmt.Errorf(
					"close Herdr pane %s (intent retained): %w",
					seat.HerdrPane,
					errors.Join(err, confirmErr),
				)
			}
			endStep(steps, "terminal absent confirmed after the close failure")
		} else {
			endStep(steps, "pane.close acknowledged")
		}
	}
	if err := spawn.RetireHerdrSeatRecords(ctx, state, values.SIDDir, seat.SeatID); err != nil {
		return err
	}
	endStep(steps, "seat retired: %s", seat.SeatID)
	return nil
}

// Pin every path component before opening the detached worker's append sink.
func openEndWorkerLog(path, name string) (_ *os.File, returnErr error) {
	directory, err := endWorkerLogDirectory(path)
	if err != nil {
		return nil, fmt.Errorf("open end worker log directory: %w", err)
	}
	defer func() { returnErr = errors.Join(returnErr, directory.Close()) }()
	info, err := directory.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat end worker log directory: %w", err)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("end worker log directory is not a protected user directory")
	}
	fd, err := unix.Openat(
		int(directory.Fd()),
		name,
		unix.O_CREAT|unix.O_WRONLY|unix.O_APPEND|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC,
		0o600,
	)
	if err != nil {
		return nil, fmt.Errorf("open end worker log leaf: %w", err)
	}
	log := os.NewFile(uintptr(fd), name)
	info, err = log.Stat()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("stat end worker log: %w", err), log.Close())
	}
	owner, ok = info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || owner.Nlink != 1 || !info.Mode().IsRegular() ||
		info.Mode().Perm()&0o077 != 0 {
		return nil, errors.Join(errors.New("end worker log is not a private single-link regular file"), log.Close())
	}
	return log, nil
}

func endWorkerLogDirectory(path string) (*os.File, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve end worker log directory: %w", err)
	}
	directory, err := os.Open(string(filepath.Separator))
	if err != nil {
		return nil, fmt.Errorf("open end worker log root: %w", err)
	}
	parts := strings.Split(strings.TrimPrefix(absolute, string(filepath.Separator)), string(filepath.Separator))
	links := 0
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		if part == "" {
			continue
		}
		flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
		fd, openErr := unix.Openat(int(directory.Fd()), part, flags, 0)
		if errors.Is(openErr, unix.ENOENT) {
			if err := unix.Mkdirat(int(directory.Fd()), part, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
				return nil, errors.Join(
					fmt.Errorf("create end worker log directory %q: %w", part, err),
					directory.Close(),
				)
			}
			fd, openErr = unix.Openat(int(directory.Fd()), part, flags, 0)
		}
		if errors.Is(openErr, unix.ELOOP) || errors.Is(openErr, unix.ENOTDIR) {
			target, linkErr := endWorkerLogLink(directory, part)
			links++
			if linkErr != nil || links > 40 {
				return nil, errors.Join(
					fmt.Errorf("refuse end worker log alias %q: %w", part, errors.Join(linkErr, openErr)),
					directory.Close(),
				)
			}
			if filepath.IsAbs(target) {
				if err := directory.Close(); err != nil {
					return nil, fmt.Errorf("close end worker alias ancestor: %w", err)
				}
				directory, err = os.Open(string(filepath.Separator))
				if err != nil {
					return nil, fmt.Errorf("open end worker alias root: %w", err)
				}
			}
			parts = append(strings.Split(target, string(filepath.Separator)), parts...)
			continue
		}
		if openErr != nil {
			return nil, errors.Join(
				fmt.Errorf("open end worker log directory %q: %w", part, openErr),
				directory.Close(),
			)
		}
		next := os.NewFile(uintptr(fd), part)
		if err := directory.Close(); err != nil {
			return nil, errors.Join(fmt.Errorf("close end worker log ancestor: %w", err), next.Close())
		}
		directory = next
	}
	return directory, nil
}

// A trusted alias is expanded through the same descriptor walk, never followed by the kernel.
func endWorkerLogLink(directory *os.File, name string) (string, error) {
	var parent, link unix.Stat_t
	if err := unix.Fstat(int(directory.Fd()), &parent); err != nil {
		return "", fmt.Errorf("stat log alias parent: %w", err)
	}
	trusted := func(uid uint32) bool { return uid == 0 || uid == uint32(os.Geteuid()) }
	if !trusted(parent.Uid) || parent.Mode&0o022 != 0 {
		return "", errors.New("log alias parent is not protected")
	}
	if err := unix.Fstatat(int(directory.Fd()), name, &link, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", fmt.Errorf("stat log alias: %w", err)
	}
	if link.Mode&unix.S_IFMT != unix.S_IFLNK || !trusted(link.Uid) {
		return "", errors.New("log alias is not trusted")
	}
	buffer := make([]byte, 4096)
	n, err := unix.Readlinkat(int(directory.Fd()), name, buffer)
	if err != nil {
		return "", fmt.Errorf("read log alias: %w", err)
	}
	if n == 0 || n == len(buffer) {
		return "", errors.New("log alias target is empty or too long")
	}
	return string(buffer[:n]), nil
}

// A stored end intent is not authority: older binaries can leave it on a new binding.
func proveNativeEnd(
	ctx context.Context,
	db *fleetdb.Store,
	seat fleetdb.Seat,
	values paths.Values,
) (fleetdb.Seat, error) {
	proved, owned, err := gather.ProveHerdrSeat(ctx, db, gather.NewProcFS(values.ProcRoot), seat)
	if err != nil {
		return seat, fmt.Errorf("prove native end: %w", err)
	}
	if !owned {
		absent, confirmErr := endedTerminalAbsent(ctx, proved, values)
		if confirmErr != nil || !absent {
			return seat, fmt.Errorf(
				"dead end supervisor terminal absence unconfirmed: %w",
				errors.Join(confirmErr, errors.New("owner retained")),
			)
		}
	}
	return proved, nil
}
