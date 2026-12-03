package chat

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// switchVerb opens every line `pfm chat switch` prints on stderr.
const switchVerb = "pfm chat switch"

// SwitchTo is `pfm chat switch {name}`: name resolves as `pfm chat open`
// resolves it (Target) and the chat is switched to (Switch). Success is one
// stdout line; a failure one stderr line and the exit code of pfm chat's table.
func SwitchTo(ctx context.Context, name string, stdout, stderr io.Writer, runtime *pfmconfig.Runtime) int {
	var held bytes.Buffer
	line, err := switchTarget(ctx, name, &held, runtime)
	return switchAnswer(line, err, &held, stdout, stderr)
}

func switchTarget(ctx context.Context, name string, warnings io.Writer, runtime *pfmconfig.Runtime) (string, error) {
	if line, decided, err := switchLiveSeat(ctx, name, warnings, runtime); decided {
		return line, err
	}
	target, err := Target(ctx, name, runtime)
	if err != nil {
		return "", TargetFailure(err, name)
	}
	return Switch(ctx, target, warnings, runtime)
}

// switchLiveSeat switches to a live Herdr chat typed by its exact session id
// without the fleet scan Target runs: the seat liveNamedSeat proves opens
// through detachedNative, the door Switch reaches for it, and is shown.
// decided is false for every other target, and Target decides as before.
func switchLiveSeat(
	ctx context.Context,
	id string,
	warnings io.Writer,
	runtime *pfmconfig.Runtime,
) (line string, decided bool, err error) {
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return "", true, err
	}
	seat, live := liveNamedSeat(ctx, effective, id)
	if !live {
		return "", false, nil
	}
	result, err := detachedNative(withoutCaller(ctx, "open.detached"), seat, warnings, effective)
	if err != nil {
		return "", true, err
	}
	line, err = showOpened(ctx, cmp.Or(result.Name, seat.Name), result, "", warnings)
	return line, true, err
}

// liveNamedSeat is the native seat of session id when it has a name of its
// own and is proved live as detachedNative proves it. Anything else is doubt,
// left to the fleet scan: no native seat of that session, a seat with no name
// (the scan's row names it), one ending or not proved live (a revive unhides
// first), and a lookup or proof that failed, logged here.
func liveNamedSeat(ctx context.Context, effective pfmconfig.Runtime, id string) (fleetdb.Seat, bool) {
	seat, found, err := nativeSeat(ctx, effective, id, "")
	if err == nil && found && seat.SessionID == id && seat.Name != "" && !seat.EndPending {
		var alive bool
		if _, alive, err = nativeAlive(ctx, seat, effective.Paths); err == nil {
			return seat, alive
		}
	}
	if err != nil {
		obs.Logger(ctx).Warn("pfm chat switch: the fleet scan resolves the target", "target", id, obs.FieldErr, err)
	}
	return seat, false
}

// Switch shows target to the person and leaves the calling chat running. A
// chat that is not live is unhidden first (unhide); the chat then opens as the
// chat MCP's open action opens it (OpenDetachedTarget): a live chat stays
// where it sits, a resumable one is revived detached. showOpened brings it
// before the person. warnings receives what the open reports on the way.
func Switch(
	ctx context.Context,
	target headless.Chat,
	warnings io.Writer,
	runtime *pfmconfig.Runtime,
) (string, error) {
	if !target.Live {
		if err := unhide(ctx, target.ID, runtime); err != nil {
			return "", err
		}
	}
	result, err := OpenDetachedTarget(ctx, target, warnings, runtime)
	if err != nil {
		return "", err
	}
	reach := "reach it with pfm chat open " + cmp.Or(target.ID, target.Name, target.Socket)
	return showOpened(ctx, cmp.Or(result.Name, target.Name, target.ID), result, reach, warnings)
}

// unhide lifts a chat's kill through the one unkill door (kill.Manager.Unkill)
// before it opens; a chat that is not hidden is left as it is.
func unhide(ctx context.Context, id string, runtime *pfmconfig.Runtime) (returnErr error) {
	if id == "" {
		return nil
	}
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		return err
	}
	var report bytes.Buffer
	database, manager, code := fleet.OpenKillManager(&report, effective)
	if code != 0 {
		return fmt.Errorf("unhide %s: %s", id, joinLines(report.String()))
	}
	defer func() { returnErr = errors.Join(returnErr, database.Close()) }()
	if _, err := manager.Unkill(ctx, id); err != nil {
		return fmt.Errorf("unhide %s: %w", id, err)
	}
	return nil
}

// showOpened brings an opened chat before the person: a Herdr chat is focused
// where it sits for a caller on its Herdr server, never moved and the caller's
// pane never closed; any other chat stays open detached, the line saying how
// to reach it.
func showOpened(
	ctx context.Context,
	name string,
	result action.OpenResult,
	reach string,
	warnings io.Writer,
) (string, error) {
	for _, warning := range result.Warnings {
		fmt.Fprintf(warnings, "%s: WARNING: %s\n", switchVerb, warning)
	}
	if result.Pane == "" {
		return fmt.Sprintf("opened %s detached\t%s", name, joinLines(result.Detail, reach)), nil
	}
	here, err := herdrViewerOn(ctx, result.Socket)
	if err == nil && !here {
		return fmt.Sprintf("opened %s detached\t%s", name, result.Detail), nil
	}
	if err == nil {
		err = herdr.FocusPane(ctx, result.Socket, result.Pane)
	}
	if err != nil {
		return "", fmt.Errorf("%s is open but not focused (%s): %w", name, result.Detail, err)
	}
	return fmt.Sprintf("switched to %s\t%s", name, result.Detail), nil
}

// switchAnswer prints a switch's outcome: its line on stdout and the held
// warnings on stderr, or one stderr line naming the cause with the held lines
// folded in, and the exit code of pfm chat's table (a refusal's own code).
func switchAnswer(line string, err error, held *bytes.Buffer, stdout, stderr io.Writer) int {
	if err == nil {
		if _, err = io.Copy(stderr, held); err == nil {
			_, err = fmt.Fprintln(stdout, line)
		}
		if err == nil {
			return 0
		}
		held.Reset()
	}
	code := spawn.FailureCode(err)
	var refusal Refusal
	if errors.As(err, &refusal) {
		code = refusal.Code
	}
	fmt.Fprintf(stderr, "%s: %s\n", switchVerb, joinLines(err.Error(), held.String()))
	return code
}

// joinLines joins the non-blank lines of texts with "; ": a switch's failure is
// one stderr line whatever its steps printed.
func joinLines(texts ...string) string {
	var lines []string
	for _, text := range texts {
		for line := range strings.Lines(text) {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	return strings.Join(lines, "; ")
}
