package fleetdb

import (
	"context"
	"testing"
)

func TestCommsRoundTripIsNewestFirstAndBounded(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	events := []CommsEvent{
		{
			AtNS: 10, Kind: KindCall, SenderSession: "sender-session", SenderLabel: "alpha", SenderUUID: "sender-uuid",
			Target: "beta", ReceiverSocket: "cc-beta", ReceiverPane: "%1", Message: "first\nverbatim",
		},
		// "group" is a historical kind: the CHECK constraint and GroupName/Members stay for rows on disk.
		{
			AtNS: 20, Kind: "group", SenderLabel: "alpha", Target: "bet*",
			GroupName: "crew", Members: `["beta"]`, Message: "second ⏎ verbatim",
		},
		{
			AtNS: 30, Kind: KindSpawn, SenderSession: "parent", Target: "child",
			ReceiverSocket: "cx-child", Message: "initial prompt",
		},
		{
			AtNS:        30,
			Kind:        KindCall,
			SenderLabel: "newest tie",
			Target:      "child",
			Message:     "newest row at the same timestamp",
		},
	}
	for _, event := range events {
		must(t, state.RecordComms(ctx, event))
	}
	got, err := state.CommsSince(ctx, 20, 3)
	must(t, err)
	want := []CommsEvent{events[3], events[2], events[1]}
	for index := range want {
		want[index].ID = got[index].ID
	}
	expect(t, "CommsSince()", want)(got, nil)
	expect(t, "healthy empty CommsSince()", []CommsEvent{})(state.CommsSince(ctx, 31, 5))
}

func TestCommsRejectsUnknownKind(t *testing.T) {
	t.Parallel()
	err := openTestStore(t).RecordComms(context.Background(), CommsEvent{Kind: "reload", Message: "excluded"})
	want := "record comms event: constraint failed: CHECK constraint failed: kind IN ('call','group','spawn') (275)"
	if errorText(err) != want {
		t.Fatalf("RecordComms() error = %v, want %q", err, want)
	}
}

// TestCommsVersionMovesForTheStoresOwnWrites pins the other half of the stamp:
// SQLite does not move data_version for the connection that committed, so a
// Store that records an event itself must still see its own ledger change.
func TestCommsVersionMovesForTheStoresOwnWrites(t *testing.T) {
	t.Parallel()
	state := openTestStore(t)
	ctx := context.Background()
	before, err := state.CommsVersion(ctx)
	must(t, err)
	must(t, state.RecordComms(ctx, CommsEvent{AtNS: 5, Kind: KindCall, Target: "t", Message: "m"}))
	after, err := state.CommsVersion(ctx)
	must(t, err)
	if after == before {
		t.Fatalf("stamp stayed %+v after the store's own commit", before)
	}
}
