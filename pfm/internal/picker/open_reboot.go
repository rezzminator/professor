// open_reboot.go: a picked live chat reloaded or rebooted before it is shown.

package picker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// rebootToMatch reboots a live chat born under another account or cache once the person says so; a reboot that
// fails leaves the chat to be attached as it is. An omp chat is never asked about: its cache is chosen chat by
// chat, so the picker holds no other one to match it to.
func rebootToMatch(
	ctx context.Context, verbs chatrouter.Verbs, row compose.Row, primary int, cache1H bool, stderr io.Writer,
) error {
	if row.Kind != compose.LiveClaude && row.Kind != compose.LiveCodex {
		return nil
	}
	born, want := row.C1H, cache1H
	if row.Kind == compose.LiveCodex {
		born, want = false, false
	}
	reboot, err := openGate.Confirm(ctx, action.GateRequest{
		Name: row.Name, BirthAccount: row.Account, PrimaryAccount: primary,
		BirthCache1H: born, WantCache1H: want,
	})
	if err != nil {
		return fmt.Errorf("open gate: %w", err)
	}
	if !reboot {
		return nil
	}
	if err := reloadRow(ctx, verbs, row, primary, cache1H, false, stderr); err != nil {
		fmt.Fprintf(stderr, "pfm: reboot-to-match failed; attaching the live chat as-is: %v\n", err)
	}
	return nil
}

// reloadRow reloads row's live chat on account: force now, else once its turn ends.
func reloadRow(
	ctx context.Context,
	verbs chatrouter.Verbs,
	row compose.Row,
	account int,
	cache1H, force bool,
	stderr io.Writer,
) error {
	socket := row.Socket
	if row.Backend != spawn.BackendHerdr {
		var err error
		if socket, err = verbs.Runtime.Paths.SocketUnder(row.Socket); err != nil {
			return err
		}
	}
	cache := "5m"
	if cache1H {
		cache = "1h"
	}
	receipt, err := verbs.Reload(ctx, chatrouter.ReloadRequest{
		Socket: socket, Pane: row.PaneID, Account: account, Cache: cache, Force: force,
	})
	if err != nil {
		return err
	}
	if receipt = strings.TrimSpace(receipt); receipt != "" {
		fmt.Fprintln(stderr, receipt)
	}
	return nil
}

// rebootRow is the reboot key: a live chat restarts now on account; a stored one is left to the open that follows.
func rebootRow(
	ctx context.Context,
	row compose.Row,
	account int,
	cache1H bool,
	stderr io.Writer,
	runtime pfmconfig.Runtime,
) error {
	if row.Kind == compose.LiveSplit || row.ID == "" {
		return errors.New("a split live row cannot be rebooted as one chat")
	}
	if !row.Kind.IsLiveSeat() {
		return nil
	}
	fmt.Fprintf(stderr, "pfm: rebooting %s\n", row.ID)
	return reloadRow(ctx, newVerbs(&runtime, stderr), row, account, cache1H, true, stderr)
}
