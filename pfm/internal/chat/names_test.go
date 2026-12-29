package chat

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestLiveSeatsNeverAnswerForAKilledOrResumableRow is the reverse lookup the
// delivery footer is built from: the caller's live seat answers with its name,
// a killed seat never does — its tombstone must not collide with the chat that
// took its name — and a resumable row has no seat to answer from.
func TestLiveSeatsNeverAnswerForAKilledOrResumableRow(t *testing.T) {
	rows := []compose.Row{
		{
			ID:     "5a3bb7cb-258d",
			Name:   "LUNA:ORCHESTRATOR",
			Kind:   compose.LiveClaude,
			Socket: "cc-1788256324-1866070-42739",
			PaneID: "%0",
		},
		{
			ID:     "5a3bb7cb-258d",
			Name:   "LUNA:ORCHESTRATOR (old)",
			Kind:   compose.LiveClaude,
			Socket: "cc-dead",
			PaneID: "%0",
			Killed: true,
		},
		{ID: "resume-only", Name: "Resume", Kind: compose.ResumeClaude, Socket: "cc-2"},
	}
	seats := RosterCandidates(liveSeats(rows))
	if name, found := resolve.ResolveRosterSeat(
		seats,
		resolve.Identity{ID: "5a3bb7cb-258d"},
	); !found ||
		name != "LUNA:ORCHESTRATOR" {
		t.Fatalf("sender name = (%q,%t), want the live seat's name", name, found)
	}
	if name, found := resolve.ResolveRosterSeat(seats, resolve.Identity{ID: "resume-only"}); found || name != "" {
		t.Fatalf("sender name (resumable) = (%q,%t), want not found", name, found)
	}
}

// TestNameResolverReportsAScanFailureNotAMiss pins the root law at the sender
// name: a fleet that could not be read is an error, never "not in the roster".
func TestNameResolverReportsAScanFailureNotAMiss(t *testing.T) {
	root := testjail.Fleet(t)
	blocker := filepath.Join(root, "blocker")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvCacheDB, filepath.Join(blocker, "index.db"))
	resolver := NameResolver{}
	if _, found, err := resolver.SenderName(
		context.Background(),
		resolve.Identity{ID: "x", Session: "cc-x"},
	); err == nil ||
		found {
		t.Fatalf("SenderName over an unreadable fleet = found %t err %v, want the error", found, err)
	}
}

func TestLiveSeatsKeepsANativeReservationBeforePanePublication(t *testing.T) {
	rows := []compose.Row{{
		Backend: "herdr", SeatID: "birth-seat", ID: "provisional-session",
		Kind: compose.LiveClaude, Name: "new-chat", Socket: "/tmp/jail/herdr.sock",
		SessionName: "new-chat", // compose's native SessionName is a label, never a pane address.
	}}
	if seats := liveSeats(rows); len(seats) != 1 || seats[0].SeatID != "birth-seat" {
		t.Fatalf("liveSeats = %#v, want the reservation kept", seats)
	}
}
