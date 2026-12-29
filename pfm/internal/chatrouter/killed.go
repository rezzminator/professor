package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// pfm's kill ledger is what the picker, `pfm ls`, fleet and the archiver read as killed. crosschat keeps a
// chat's kill too, so every kill and unkill pfm asks of it is written here as well, and ImportKills brings over
// one made straight in crosschat.

// LedgerKill marks the conversation session killed in pfm's ledger, a Codex one under its lineage's root.
func (verbs Verbs) LedgerKill(ctx context.Context, session string) error {
	return verbs.ledger(ctx, session, func(database *store.Store, ids []string) error {
		return database.Kill(ctx, store.Killed{ID: ids[0], KilledAt: clock.Real.Now().Unix()})
	})
}

// LedgerUnkill lifts the kill on session and its Codex lineage, and reports whether one stood.
func (verbs Verbs) LedgerUnkill(ctx context.Context, session string) (removed bool, err error) {
	err = verbs.ledger(ctx, session, func(database *store.Store, ids []string) error {
		for _, id := range ids {
			lifted, err := database.Unkill(ctx, id)
			if err != nil {
				return err
			}
			removed = removed || lifted
		}
		return nil
	})
	return removed, err
}

// ledger runs write on the ids pfm's ledger holds session under, the one a kill is written to first.
func (verbs Verbs) ledger(ctx context.Context, session string, write func(*store.Store, []string) error) error {
	if session == "" || strings.HasPrefix(session, pendingID) {
		return nil // no conversation yet: nothing lists it
	}
	database, err := store.Open(store.WithWarningWriter(verbs.Warnings))
	if err != nil {
		return err
	}
	ids, err := ledgerIDs(ctx, database, session)
	if err == nil {
		err = write(database, ids)
	}
	return errors.Join(err, database.Close())
}

func ledgerIDs(ctx context.Context, database *store.Store, session string) ([]string, error) {
	lineage, found, err := database.CodexLineage(ctx, session)
	if err != nil || !found {
		return []string{session}, err
	}
	ids := append([]string{lineage.RootID}, lineage.MemberIDs...)
	if !slices.Contains(ids, session) {
		ids = append(ids, session)
	}
	return ids, nil
}

// ImportKills writes into pfm's ledger each ended chat crosschat holds killed and the ledger does not. crosschat
// lifts its own mark when a chat runs again, so a resumed one is not killed anew. Every kill is read, however old.
func (verbs Verbs) ImportKills(ctx context.Context, database *store.Store) error {
	server, err := verbs.connect(ctx)
	if err != nil {
		return err
	}
	defer server.close()
	answer, err := words(
		ctx,
		server,
		newRequest("ls", map[string]any{flagJSON: true, keyKilled: true, keyUncapped: true}),
	)
	if err != nil {
		return err
	}
	var listing struct {
		Chats []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
			KilledAt  int64  `json:"killed_at"`
		} `json:"chats"`
	}
	if err := json.Unmarshal(answer.JSON, &listing); err != nil {
		return fmt.Errorf("read crosschat ls --killed --json: %w", err)
	}
	for _, chat := range listing.Chats {
		if chat.KilledAt == 0 || chat.State != stateEnded || chat.SessionID == "" ||
			strings.HasPrefix(chat.SessionID, pendingID) {
			continue
		}
		ids, err := ledgerIDs(ctx, database, chat.SessionID)
		if err != nil {
			return err
		}
		_, held, err := database.Killed(ctx, ids[0])
		if err != nil {
			return err
		}
		if !held {
			at := time.UnixMilli(chat.KilledAt).Unix()
			if err := database.Kill(ctx, store.Killed{ID: ids[0], KilledAt: at}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Scheduled is every ledger id of the chats crosschat holds a schedule for, after moving pfm's own schedules
// there: such a chat is never archived, as its fire could not bring its transcript back. A schedule naming no
// chat crosschat knows protects nothing.
func (verbs Verbs) Scheduled(ctx context.Context, database *store.Store) (map[string]bool, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return nil, err
	}
	defer server.close()
	_ = verbs.moveSchedules(ctx, server) // what stayed behind is already named
	rows, _, err := listSchedules(ctx, server, map[string]any{flagJSON: true})
	if err != nil {
		return nil, err
	}
	scheduled := map[string]bool{}
	for index := range rows {
		row := &rows[index]
		answer, err := verbs.request(ctx, server, "resolve", row.To, nil, nil, codeNoSuchChat)
		if err != nil {
			return nil, fmt.Errorf("find the chat schedule %d wakes: %w", row.ID, err)
		}
		if answer.Exit == codeNoSuchChat {
			continue
		}
		var target resolved
		if err := json.Unmarshal(answer.JSON, &target); err != nil {
			return nil, fmt.Errorf("read crosschat resolve: %w", err)
		}
		ids, err := ledgerIDs(ctx, database, target.SessionID)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			scheduled[id] = true
		}
	}
	return scheduled, nil
}
