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
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/reload"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

type (
	restoredOpenKey struct{}
	restoredGate    struct{}
)

func (restoredGate) Confirm(ctx context.Context, _ action.GateRequest) (bool, error) {
	return false, ctx.Err()
}

// OpenRestoredID resumes a restored pane without an interactive decision.
func OpenRestoredID(ctx context.Context, id string, stdout, stderr io.Writer, runtime *config.Runtime) (code int) {
	if id == "" {
		fmt.Fprintln(stderr, "pfm chat open: restored session ID is required")
		return 2
	}
	effective, err := config.RuntimeOrDefault(runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return 1
	}
	ctx = context.WithValue(ctx, restoredOpenKey{}, true)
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
		// The open births where this placement said, without asking again.
		return OpenID(WithPlacement(ctx, choice), id, stdout, stderr, &effective)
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
		seat, err = prepareRestoredSeat(ctx, id, effective, choice, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat open: restored recovery: %v\n", err)
			return 1
		}
	}
	refused := restoreNative(ctx, effective, seat, choice, !found, stdout, stderr)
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
	created bool,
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
	if !created {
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
	run, err := db.ReadSeatRun(seat.SeatID)
	if err != nil {
		return fmt.Errorf("read restored recipe: %w", err)
	}
	resumed := seat
	if resumed.SessionID, err = resumedSession(ctx, runtime, seat, nil, stderr); err != nil {
		return err
	}
	run, fresh, err := nativeLaunch(ctx, runtime, run, resumed, stderr)
	if err != nil {
		return err
	}
	run.Env = append(
		herdr.StripReporter(run.Env),
		herdr.EnvMarker+"=1",
		herdr.EnvSocket+"="+choice.HerdrSocket,
		herdr.EnvPane+"="+choice.HerdrPane,
		"TMUX=",
	)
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
	current, found, err := db.Seat(ctx, seat.SeatID)
	if err != nil {
		return fmt.Errorf("read restored owner: %w", err)
	}
	if !found || current.SessionID != seat.SessionID || current.HerdrSocket != seat.HerdrSocket ||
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
	current.UpdatedAt = clock.Real.Now().Unix() // the restored launch's birth window counts from here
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
	if err := db.WriteSeatRun(seat.SeatID, run); err != nil {
		return fmt.Errorf("write restored recipe: %w", err)
	}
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
	return action.Dispatch(stdout, spawn.HerdrSeatHostLine(current.SeatID))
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

func prepareRestoredSeat(
	ctx context.Context,
	id string,
	runtime config.Runtime,
	choice spawn.BackendChoice,
	stderr io.Writer,
) (fleetdb.Seat, error) {
	if err := herdr.CheckProtocol(ctx, choice.HerdrSocket); err != nil {
		return fleetdb.Seat{}, err
	}
	rows, err := Rows(ctx, stderr, &runtime)
	if err != nil {
		return fleetdb.Seat{}, err
	}
	// A chat Claude Code continued in another session resumes its newest segment.
	if id, err = resumeTail(ctx, runtime, id, "", rows, stderr); err != nil {
		return fleetdb.Seat{}, err
	}
	var row compose.Row
	found := false
	for index := range rows {
		candidate := &rows[index]
		if answersTo(candidate, id) {
			row = *candidate
			found = true
			break
		}
	}
	if !found {
		return fleetdb.Seat{}, fmt.Errorf("chat %q is not indexed", id)
	}
	if row.SeatID != "" {
		// No seat holds id, so this seat answers to it through its continued
		// chat: a seat born here would resume that chat beside it.
		return fleetdb.Seat{}, fmt.Errorf(
			"chat %s is carried by native seat %s; open it with pfm chat open %s instead", id, row.SeatID, id,
		)
	}
	var relocated string
	if row.CWD, relocated = launchnotice.Relocate(row.CWD, runtime.Paths.Home); relocated != "" {
		fmt.Fprintf(stderr, "pfm chat open: %s\n", relocated)
	}
	// A lost display name must not prevent restoring the indexed identity.
	if row.Name == "" {
		row.Name = id
	}
	engineID := compose.EngineForKind(row.Kind)
	account := row.Account
	if account == 0 {
		account = runtime.Config.PrimaryAccountFor(engineID, 1)
	}
	recipe, err := restoredRecipe(row, id, account, runtime, stderr)
	if err != nil {
		return fleetdb.Seat{}, err
	}
	prepared, err := spawn.PrepareHerdr(
		ctx,
		spawn.HerdrRequest{
			Choice: choice,
			Paths:  runtime.Paths,
			Run:    *recipe,
			Seat:   fleetdb.Seat{SessionID: id, Engine: string(engineID), Name: row.Name},
		},
	)
	return prepared.Seat, err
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

// nativeResumeRow is the resumable row a dead native seat revives from in its
// engine's own tmux server: the fleet's row for its newest segment, with no
// seat, socket or pane of its own yet.
func nativeResumeRow(
	ctx context.Context,
	seat fleetdb.Seat,
	runtime config.Runtime,
	stderr io.Writer,
) (row compose.Row, returnErr error) {
	row = nativeRow(seat)
	rows, err := resumeRows(ctx, seat, runtime, stderr)
	if err != nil {
		return row, err
	}
	for index := range rows {
		candidate := &rows[index]
		if answersTo(candidate, seat.SessionID) {
			row = *candidate
			break
		}
	}
	if row.ID, err = resumedSession(ctx, runtime, seat, rows, stderr); err != nil {
		return row, err
	}
	if row.CWD == "" {
		db := fleetdb.OpenSharedState(ctx, runtime.Paths)
		defer func() { returnErr = errors.Join(returnErr, db.Close()) }()
		run, err := db.ReadSeatRun(seat.SeatID)
		if err != nil {
			return row, err
		}
		row.CWD = run.CWD
	}
	if row.Account == 0 {
		row.Account = runtime.Config.PrimaryAccountFor(pfmengine.ID(seat.Engine), runtime.Config.ImplicitAccount())
	}
	row.Backend, row.Socket, row.PaneID, row.SeatID = "", "", "", ""
	row.Kind = compose.ResumeKindFor(row.Kind)
	return row, nil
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
	tail, _, err := reload.ContinuedSession(ctx, id, stderr)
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
