//go:build jail

package fleetdb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSeatConcurrentUpdates(t *testing.T) {
	state := openTestStore(t)
	ctx := context.Background()
	original := Seat{SeatID: "owner", Backend: "herdr", State: "live", Name: "old"}
	putSeats(t, state, original)
	renamed, bound := original, original
	renamed.Name = "new"
	bound.SessionID = "new-session"
	must(t, state.UpdateSeat(ctx, original, bound))
	must(t, state.UpdateSeat(ctx, original, renamed))
	want := renamed
	want.SessionID = bound.SessionID
	wantSeat(t, "concurrently owned fields", want)(state.Seat(ctx, original.SeatID))
	must(t, state.DeleteSeat(ctx, original.SeatID))
	if err := state.UpdateSeat(ctx, original, renamed); err == nil {
		t.Fatal("stale update resurrected deleted seat")
	}
	wantNoSeat(t, state, original.SeatID)
}

func TestSeatRun(t *testing.T) {
	state, values := openFileTestStore(t)
	run := SeatRun{Binary: "/bin/echo", Args: []string{"hello world"}, CWD: values.Home, CostLedger: true}
	must(t, state.WriteSeatRun("seat-1", run))
	dir := filepath.Join(filepath.Dir(values.StateDB), "seats")
	must(t, os.Symlink(filepath.Join(dir, "seat-1.json"), filepath.Join(dir, "linked.json")))
	if _, err := state.ReadSeatRun("linked"); err == nil {
		t.Fatal("followed a symlink launch recipe")
	}
	expect(t, "ReadSeatRun()", run)(state.ReadSeatRun("seat-1"))
	for _, id := range []string{"", "..", "../other", "a/b"} {
		if err := state.WriteSeatRun(id, run); err == nil {
			t.Fatalf("unsafe id %q accepted", id)
		}
	}
	if _, err := state.ReadSeatRun("missing"); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing run = %v", err)
	}
}

// A recipe whose row is gone (its delete died halfway) goes with a later seat
// delete; a fresh one may be a reservation about to write its row, and stays.
func TestDeleteSeatSweepsOrphanedRecipes(t *testing.T) {
	state, values := openFileTestStore(t)
	ctx := context.Background()
	recipe := SeatRun{Binary: "/bin/echo", CWD: values.Home}
	old := time.Now().Add(-2 * seatRunOrphanGrace)
	for _, id := range []string{"orphan", "kept", "fresh", "ended"} {
		must(t, state.WriteSeatRun(id, recipe))
		if id != "fresh" {
			path := filepath.Join(filepath.Dir(values.StateDB), "seats", id+".json")
			must(t, os.Chtimes(path, old, old))
		}
	}
	must(t, state.PutSeat(ctx, Seat{SeatID: "kept", Backend: "herdr", State: "live"}))
	must(t, state.DeleteSeat(ctx, "ended"))
	for id, want := range map[string]bool{"orphan": false, "ended": false, "kept": true, "fresh": true} {
		_, err := state.ReadSeatRun(id)
		if got := err == nil; got != want || (!want && !errors.Is(err, os.ErrNotExist)) {
			t.Errorf("recipe %s present=%t (%v), want %t", id, got, err, want)
		}
	}
}

func TestReadSeatsPreservesLegacyDatabase(t *testing.T) {
	state, values := openFileTestStore(t)
	run(t, state, "DROP TABLE seat; PRAGMA user_version=5")
	rows, err := ReadSeats(context.Background(), values)
	if err != nil || len(rows) != 0 {
		t.Fatalf("legacy seat read=%+v %v", rows, err)
	}
	// The read-only lookup migrates no durable state.
	wantScalar(t, state.db, "PRAGMA user_version", 5)
}

func TestSeatLivePaneAtomicOwnership(t *testing.T) {
	for _, mode := range []string{"put", "bind", "revive", "stale-patch"} {
		t.Run(mode, func(t *testing.T) {
			state, values := openFileTestStore(t)
			ctx := context.Background()
			stores := []*Store{state, openState(t, values.StateDB)}
			originals := make([]Seat, 2)
			for i := range originals {
				originals[i] = herdrSeat(fmt.Sprintf("seat-%d", i), "w6:p3")
				if mode != "put" {
					before := originals[i]
					if mode == "bind" || mode == "stale-patch" {
						before.HerdrPane = ""
					} else {
						before.State = "failed"
					}
					putSeats(t, state, before)
					originals[i] = before
				}
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			var wg sync.WaitGroup
			for i := range originals {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					before := originals[i]
					after := before
					after.HerdrPane = "w6:p3"
					after.State = "live"
					if mode == "put" {
						results <- stores[i].PutSeat(ctx, after)
					} else {
						results <- stores[i].UpdateSeat(ctx, before, after)
					}
				}(i)
			}
			close(start)
			wg.Wait()
			close(results)
			wins := 0
			for err := range results {
				if err == nil {
					wins++
				} else if !strings.Contains(err.Error(), "already owned") {
					t.Fatalf("conflict error = %v", err)
				}
			}
			if wins != 1 {
				t.Fatalf("concurrent %s admitted %d live owners, want exactly one", mode, wins)
			}
			owner, found, err := state.SeatByPane(ctx, "/fixture/herdr.sock", "w6:p3")
			if err != nil || !found {
				t.Fatalf("owner=%+v %v %v", owner, found, err)
			}
			// A stale metadata-only patch cannot overwrite the winning address or state.
			for i, before := range originals {
				if before.SeatID == owner.SeatID && mode != "put" {
					after := before
					after.Name = "renamed"
					if err := state.UpdateSeat(ctx, before, after); err != nil {
						t.Fatalf("stale metadata patch %d: %v", i, err)
					}
				}
			}
			rows, err := state.Seats(ctx)
			must(t, err)
			live := 0
			for _, row := range rows {
				if row.State == "live" && row.HerdrPane == "w6:p3" {
					live++
				}
			}
			if live != 1 {
				t.Fatalf("stored live owners=%d rows=%+v", live, rows)
			}
		})
	}
}
