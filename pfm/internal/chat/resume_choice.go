package chat

import (
	"context"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// resumeChoiceKey marks an open whose account and cache a resume walk chose (WithResumeChoice).
type resumeChoiceKey struct{}

// WithResumeChoice marks ctx's open, when chosen, as the resume a picker walk chose: a native seat that
// is gone then opens under the walk's account and cache (resumeNativeUnder) instead of the ones its
// recorded recipe names. Unchosen, ctx is returned as it is.
func WithResumeChoice(ctx context.Context, chosen bool) context.Context {
	if !chosen {
		return ctx
	}
	return context.WithValue(ctx, resumeChoiceKey{}, true)
}

// resumeChosen reports whether ctx's open carries a resume walk's choice.
func resumeChosen(ctx context.Context) bool { return ctx.Value(resumeChoiceKey{}) == true }

// resumeNativeUnder opens the chat of seat, a native seat that is gone, as a tmux chat's resume row
// opens: planned afresh under account (0 keeps the chat's own), primary and cache1H, on the placement
// the open decides, the seat retired once the chat is open.
func resumeNativeUnder(
	ctx context.Context,
	runtime config.Runtime,
	seat fleetdb.Seat,
	account, primary int,
	cache1H bool,
	stdout, stderr io.Writer,
) int {
	row, err := nativeResumeRow(ctx, seat, runtime, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat open: %v\n", err)
		return 1
	}
	if account != 0 {
		row.Account = account
	}
	row.C1H = cache1H
	return openRowReplacing(ctx, row, primary, cache1H, "", stdout, stderr, runtime, &seat)
}

// resumeRows is the fleet a dead native seat's resume is checked against: the
// look its Enter took, or a scan when there is none or it does not hold the chat.
func resumeRows(
	ctx context.Context,
	seat fleetdb.Seat,
	runtime config.Runtime,
	stderr io.Writer,
) ([]compose.Row, error) {
	if look, taken := ctx.Value(lookKey{}).(*fleet.Look); taken {
		rows, err := look.Rows(ctx, pfmengine.ID(seat.Engine), seat.SessionID)
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat open: read the picked chat's rows, scanning every chat instead: %v\n", err)
		} else if rows != nil {
			return rows, nil
		}
	}
	return Rows(ctx, stderr, &runtime)
}
