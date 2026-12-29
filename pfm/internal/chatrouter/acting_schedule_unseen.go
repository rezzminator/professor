package chatrouter

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
)

// markUnseen fills each row's Unseen from the time the picker or an open last saw its chat. A row it cannot
// tell reads "?", and is named unless its chat ended or was renamed; an error is pfm no longer waiting, which
// ends the reading once.
func (verbs Verbs) markUnseen(ctx context.Context, server *conn, rows []ScheduleRow) error {
	state := fleetdb.OpenSharedState(ctx, verbs.Runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			fmt.Fprintf(verbs.Warnings, "pfm chat schedule ls: close shared state: %v\n", err)
		}
	}()
	sessions := map[string]string{}
	for index := range rows {
		row := &rows[index]
		row.Unseen = "-"
		fired, err := time.ParseInLocation(ScheduleTime, row.LastAt, time.Local)
		if err != nil {
			continue // "-": never fired
		}
		chatID := row.ToChat
		if chatID == "" {
			chatID = row.To
		}
		unseen, err := verbs.firedSince(ctx, server, state, sessions, chatID, fired)
		row.Session = sessions[chatID]
		var refusal pfmcall.Refusal
		switch {
		case err != nil && ctx.Err() != nil:
			return err
		case errors.As(err, &refusal) &&
			(refusal.Status == pfmcall.StatusNotFound || refusal.Status == pfmcall.StatusAmbiguous):
			row.Unseen = "?" // an ended or renamed chat: crosschat looked and names none, nothing failed
		case err != nil:
			fmt.Fprintf(verbs.Warnings, "pfm chat schedule ls: unseen of %s: %v\n", row.To, err)
			row.Unseen = "?"
		case unseen:
			row.Unseen = "yes"
		}
	}
	return nil
}

func (verbs Verbs) firedSince(
	ctx context.Context, server *conn, state *fleetdb.Store, sessions map[string]string, to string, fired time.Time,
) (bool, error) {
	if err := state.Degraded(); err != nil {
		return false, err
	}
	session, known := sessions[to]
	if !known {
		row, err := verbs.resolved(ctx, server, to)
		if err != nil {
			return false, err
		}
		session = row.address()
		sessions[to] = session
	}
	value, found, err := state.Meta(ctx, chat.OpenedKey+session)
	if err != nil || !found {
		return !found, err
	}
	opened, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return false, fmt.Errorf("read when %s was opened: %w", session, err)
	}
	// crosschat's times have whole seconds.
	return fired.After(time.Unix(0, opened).Truncate(time.Second)), nil
}
