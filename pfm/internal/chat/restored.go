package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// RestoredStart resumes session in the caller's own pane on crosschat: line is what the pane's shell runs.
type RestoredStart func(ctx context.Context, session string, choice spawn.BackendChoice) (line string, err error)

// OpenRestoredID resumes a restored pane without an interactive decision.
func OpenRestoredID(
	ctx context.Context, id string, start RestoredStart, stdout, stderr io.Writer, runtime *config.Runtime,
) (code int) {
	if id == "" {
		fmt.Fprintln(stderr, "pfm chat open: restored session ID is required")
		return 2
	}
	effective, err := config.RuntimeOrDefault(runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return 1
	}
	// Initialize the state directory before the conversation's lock file opens.
	initial, initialFound, err := nativeSeat(ctx, effective, id, "")
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: restored seat: %v\n", err)
		return 1
	}
	// The caller is looked up here so a refusal can name why the lookup failed.
	caller, callerErr := localCaller(ctx, &effective)
	choice, err := placeChat(WithCaller(ctx, "restored", caller, callerErr),
		"restored", spawn.BackendAuto, "", false, &effective)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: restored backend: %v\n", err)
		return spawn.FailureCode(err)
	}
	if choice.Backend != spawn.BackendHerdr {
		if effective.ConfigError != nil {
			fmt.Fprintf(stderr, "pfm chat open: %v\n", notRendered(cmp.Or(initial.Name, id), effective.ConfigError))
			return 1
		}
		line, err := start(ctx, id, choice)
		if err == nil {
			err = action.Dispatch(stdout, line)
		}
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
			return spawn.FailureCode(err)
		}
		return 0
	}
	// Herdr with no caller pane is a new tab's placement; a restore rebinds the pane it runs in.
	if choice.HerdrPane == "" {
		cause := ""
		if callerErr != nil {
			cause = ": " + callerErr.Error()
		}
		fmt.Fprintf(stderr, "pfm chat open: a restore must run inside the Herdr pane that is to hold the chat, "+
			"and this process was not proved to be in one%s\n", cause)
		return 1
	}
	id, lockID, err := restoredPaneConversation(ctx, effective, choice, id, initial, initialFound, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: restored pane owner: %v\n", err)
		return 1
	}
	unlock, err := fleetdb.LockSeat(ctx, effective.Paths, lockID)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: lock restored conversation: %v\n", err)
		return 1
	}
	defer func() {
		if err := unlock(); err != nil {
			fmt.Fprintf(stderr, "pfm chat open: unlock restored conversation: %v\n", err)
			code = 1
		}
	}()
	seat, found, err := nativeSeat(ctx, effective, id, "")
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: reread restored seat: %v\n", err)
		return 1
	}
	if !found {
		if id, err = restorable(ctx, id, effective, choice, stderr); err != nil {
			fmt.Fprintf(stderr, "pfm chat open: restored recovery: %v\n", err)
			return 1
		}
		seat = fleetdb.Seat{SessionID: id}
	}
	refused := restoreNative(ctx, effective, seat, choice, found, start, stdout, stderr)
	if err := restoreRefused(ctx, effective, seat, found, choice, refused); err != nil {
		fmt.Fprintf(stderr, "pfm chat open: restored recovery: %v\n", err)
		return 1
	}
	return 0
}

func restoreNative(
	ctx context.Context,
	runtime config.Runtime,
	seat fleetdb.Seat,
	choice spawn.BackendChoice,
	found bool,
	start RestoredStart,
	stdout, stderr io.Writer,
) (returnErr error) {
	if err := herdr.CheckProtocol(ctx, choice.HerdrSocket); err != nil {
		return err
	}
	if seat.EndPending {
		return fmt.Errorf("native seat %s end is pending", seat.SeatID)
	}

	body, err := herdr.SeatRequest(
		ctx,
		choice.HerdrSocket,
		"pane.get",
		map[string]string{nativePaneIDKey: choice.HerdrPane},
	)
	if err != nil {
		return fmt.Errorf("read restored caller pane: %w", err)
	}
	var pane struct {
		Type string `json:"type"`
		Pane struct {
			ID        string `json:"pane_id"`
			Terminal  string `json:"terminal_id"`
			Workspace string `json:"workspace_id"`
			Tab       string `json:"tab_id"`
		} `json:"pane"`
	}
	if err := json.Unmarshal(body, &pane); err != nil {
		return fmt.Errorf("decode restored caller pane: %w", err)
	}
	if pane.Type != nativePaneInfo || pane.Pane.ID != choice.HerdrPane || pane.Pane.Terminal == "" ||
		pane.Pane.Workspace != choice.HerdrWorkspace ||
		pane.Pane.Tab == "" {
		return fmt.Errorf("invalid restored caller identity: %s", body)
	}
	if err := restoredCallerAuthority(ctx, runtime.Paths, choice.HerdrSocket, pane.Pane.ID); err != nil {
		return err
	}
	if found {
		proc := gather.NewProcFS(runtime.Paths.ProcRoot)
		dead, err := gather.HerdrSeatRetired(ctx, proc, seat)
		// This explicit repair runs in its own proved pane, never at a stale target.
		// Legacy seats lack a birth: completed supervisor absence is required, and
		// an RPC/metadata error is not converted into permission.
		if err == nil && !dead && seat.SeatHostPID == 0 {
			dead, err = gather.HerdrSupervisorAbsent(proc, seat)
		}
		if err != nil {
			return fmt.Errorf("prove old restored owner dead: %w", err)
		}
		if !dead {
			return fmt.Errorf(
				"native seat %s still owns a live supervisor in %s; refusing restored rebind",
				seat.SeatID,
				seat.HerdrPane,
			)
		}
	}

	db := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
	// A caller pane hosting another live chat is never rebound: its process is
	// that chat's, so nothing would exec the seat host, and the rebound seat
	// would name a pane another chat owns.
	host, hosts, err := db.SeatByPane(ctx, choice.HerdrSocket, choice.HerdrPane)
	if err != nil {
		return fmt.Errorf("read the chat Herdr pane %s hosts: %w", choice.HerdrPane, err)
	}
	if hosts && host.SeatID != seat.SeatID {
		// Another chat's seat keeps the pane unless its supervisor is proved dead.
		host, hosts, err = gather.HerdrPaneHolder(ctx, db, gather.NewProcFS(runtime.Paths.ProcRoot),
			choice.HerdrSocket, choice.HerdrPane)
		if err != nil {
			return fmt.Errorf("read the chat Herdr pane %s hosts: %w", choice.HerdrPane, err)
		}
	}
	if hosts && host.SeatID != seat.SeatID {
		return fmt.Errorf(
			"herdr pane %s hosts chat %s: resume chat %s from a pane of its own; nothing was rebound",
			choice.HerdrPane, cmp.Or(host.Name, host.SessionID), cmp.Or(seat.Name, seat.SessionID),
		)
	}
	if !found { // no seat to rebind: the start reserves this pane's
		line, err := start(ctx, seat.SessionID, choice)
		if err != nil {
			return err
		}
		return action.Dispatch(stdout, line)
	}
	run, err := db.ReadSeatRun(seat.SeatID)
	if err != nil {
		return fmt.Errorf("read restored recipe: %w", err)
	}
	resumed := seat
	if resumed.SessionID, err = resumedSession(ctx, runtime, seat, nil, stderr); err != nil {
		return err
	}
	fresh := ClaudeNeverPrompted(ctx, runtime, pfmengine.ID(seat.Engine), resumed.SessionID, stderr)
	// Preserve existing loss evidence if the producer could not be read. A chat
	// never prompted lost nothing: it has no transcript to read.
	var note string
	var noteErr error
	if !fresh {
		note, noteErr = restoredLossNote(ctx, resumed.SessionID, pfmengine.ID(seat.Engine), runtime, stderr)
	}
	if noteErr != nil {
		fmt.Fprintf(stderr, "pfm chat open: restart loss unknown: %v\n", noteErr)
	}
	current, stored, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		return fmt.Errorf("read restored owner: %w", err)
	}
	if !stored || current.SessionID != seat.SessionID || current.HerdrSocket != seat.HerdrSocket ||
		current.HerdrPane != seat.HerdrPane {
		return errors.New("restored seat owner changed before rebind")
	}
	before := current
	current.HerdrSocket = choice.HerdrSocket
	current.HerdrPane = choice.HerdrPane
	current.HerdrWorkspace = choice.HerdrWorkspace
	current.HerdrTerminalID = pane.Pane.Terminal
	current.SeatHostPID = 0
	current.SeatHostStart = 0
	current.SeatHostBirth = 0
	current.UpdatedAt = clock.Real.Now().Unix() // the restored launch's start window counts from here
	// SeatHost marks live only after the engine actually starts.
	current.State = "lost"
	if noteErr != nil {
		if note == "" {
			note = current.LostNote
		}
		if !strings.Contains(note, lostUnknown) {
			note = strings.Trim(note+"; "+lostUnknown, "; ")
		}
	}
	current.LostNote = note
	if err := db.UpdateSeat(ctx, before, current); err != nil {
		return fmt.Errorf("rebind restored seat: %w", err)
	}
	if current.Name != "" {
		// A pane with no agent yet is named by pane and tab; seat-host registers the agent after launch.
		if err := renameNativeOwned(ctx, db, current, current.Name); err != nil {
			return fmt.Errorf("restore name: %w", err)
		}
	} else if err := herdr.LabelPaneTab(
		ctx, current.HerdrSocket, current.HerdrPane, spawn.BirthTabLabel("", run.CWD), false,
	); err != nil && !errors.Is(err, herdr.ErrTabNotSole) {
		// The chat opens either way: its tab keeps its label until the chat is named.
		fmt.Fprintf(stderr, "pfm chat open: Herdr tab of pane %s keeps its label: %v\n", current.HerdrPane, err)
	}
	if current.LostNote != "" {
		title := cmp.Or(current.Name, spawn.BirthTabLabel("", run.CWD))
		if err := notifyNativeLoss(ctx, current.HerdrSocket, title, current.LostNote); err != nil {
			fmt.Fprintf(stderr, "pfm chat open: restart loss notification: %v\n", err)
		}
	}
	line, err := start(ctx, resumed.SessionID, choice)
	if err != nil {
		return err
	}
	return action.Dispatch(stdout, line)
}

// notifyNativeLoss shows note under title, never empty: Herdr refuses a
// notification without one, so an unnamed chat passes its tab's label.
func notifyNativeLoss(ctx context.Context, socket, title, note string) error {
	body, err := herdr.SeatRequest(
		ctx,
		socket,
		"notification.show",
		map[string]string{"title": title, "body": note},
	)
	if err != nil {
		return err
	}
	if err := herdr.ValidateNotificationShown(body); err != nil {
		return fmt.Errorf("loss note saved; %w", err)
	}
	return nil
}

// restorable is the session a chat no seat holds resumes: the newest segment of an indexed chat that no
// other native seat carries.
func restorable(
	ctx context.Context,
	id string,
	runtime config.Runtime,
	choice spawn.BackendChoice,
	stderr io.Writer,
) (string, error) {
	if err := herdr.CheckProtocol(ctx, choice.HerdrSocket); err != nil {
		return "", err
	}
	rows, err := Rows(ctx, stderr, &runtime)
	if err != nil {
		return "", err
	}
	// A chat Claude Code continued in another session resumes its newest segment.
	if id, err = resumeTail(ctx, runtime, id, "", rows, stderr); err != nil {
		return "", err
	}
	for index := range rows {
		row := &rows[index]
		if !answersTo(row, id) {
			continue
		}
		if row.SeatID != "" {
			// No seat holds id, so this seat answers to it through its continued
			// chat: a seat born here would resume that chat beside it.
			return "", fmt.Errorf(
				"chat %s is carried by native seat %s; open it with pfm chat open %s instead", id, row.SeatID, id,
			)
		}
		return id, nil
	}
	return "", fmt.Errorf("chat %q is not indexed", id)
}

// restoredCallerAuthority authorizes only the terminal running this explicit
// restore command, not an arbitrary pane named by inherited environment values.
func restoredCallerAuthority(ctx context.Context, values paths.Values, socket, pane string) error {
	proc := gather.NewProcFS(values.ProcRoot)
	info, err := herdr.ReadPaneProcesses(ctx, socket, pane)
	if err != nil {
		return fmt.Errorf("read restored caller shell: %w", err)
	}
	if info.Pane != pane || info.Shell <= 0 {
		return fmt.Errorf("invalid restored caller shell identity: pane %q shell %d", info.Pane, info.Shell)
	}
	seen := map[int]bool{}
	for pid := os.Getpid(); pid > 1 && !seen[pid]; {
		if pid == info.Shell {
			return nil
		}
		seen[pid] = true
		stat, err := proc.Stat(pid)
		if err != nil {
			return fmt.Errorf("prove restored caller ancestry at %d: %w", pid, err)
		}
		pid = stat.ParentPID
	}
	return fmt.Errorf("process %d is outside restored caller pane %s", os.Getpid(), pane)
}

// resumedSession is the session a resume of native seat must name: a Claude
// seat keeps its launch id after Claude Code continued its chat in a new
// session, so it resumes the newest segment instead (resumeTail). rows is a
// fleet scan the caller holds, or nil.
func resumedSession(
	ctx context.Context,
	runtime config.Runtime,
	seat fleetdb.Seat,
	rows []compose.Row,
	stderr io.Writer,
) (string, error) {
	if pfmengine.ID(seat.Engine) != pfmengine.Claude || seat.SessionID == "" {
		return seat.SessionID, nil
	}
	return resumeTail(ctx, runtime, seat.SessionID, seat.SeatID, rows, stderr)
}

// resumeTail is the session a resume of Claude chat id must name: the
// newest segment of its continued-in chain. It is refused while a live chat
// other than seat seatID answers to that segment, since a resume would start
// a second process on it. rows is a fleet scan the caller holds, checked
// whether or not the chat moved, or nil to scan only when it moved.
func resumeTail(
	ctx context.Context,
	runtime config.Runtime,
	id, seatID string,
	rows []compose.Row,
	stderr io.Writer,
) (string, error) {
	tail, _, err := continuedSession(ctx, id, stderr)
	if err != nil {
		fmt.Fprintf(
			stderr,
			"pfm WARN: chat %s: newest segment unknown (%v); resuming it, which may be an older segment\n",
			id,
			err,
		)
		tail = id
	}
	if tail == id && rows == nil {
		return tail, nil
	}
	if rows == nil {
		if rows, err = Rows(ctx, stderr, &runtime); err != nil {
			return "", fmt.Errorf("find who holds chat %s: %w", tail, err)
		}
	}
	for index := range rows {
		row := &rows[index]
		if answersTo(row, tail) && row.Kind.IsAddressable() && (seatID == "" || row.SeatID != seatID) {
			if tail == id {
				return "", fmt.Errorf(
					"chat %s is held by the live chat %q; open that chat instead", id, cmp.Or(row.ShownName(), row.ID),
				)
			}
			return "", fmt.Errorf(
				"chat %s continued in session %s, which the live chat %q holds; open that chat instead",
				id, tail, cmp.Or(row.ShownName(), row.ID),
			)
		}
	}
	return tail, nil
}
