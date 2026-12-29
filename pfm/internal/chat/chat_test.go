package chat

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// memoryFleet is testjail.Fleet's scratch fleet with the verbs' store handed
// in (fleetIndex), opened by the fleet's paths: the SQLite door serves them
// from memory, so a code path that opens the store again by path reads the
// same database. The shared state starts empty, so a reader by path (the
// native seats, the launch rows) reads an empty fleet, as in a new jail. It
// returns the root.
func memoryFleet(t *testing.T) string {
	t.Helper()
	root := testjail.Fleet(t)
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	fleetIndex = database
	t.Cleanup(func() {
		fleetIndex = nil
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	})
	return root
}
