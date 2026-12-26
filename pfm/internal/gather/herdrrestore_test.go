package gather

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestHerdrRestorePending(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, tc := range []struct {
		name          string
		serverStarted time.Time // zero: no socket file
		seatWritten   time.Time
		want          bool
	}{
		{"pane the server restored, launch not started", now.Add(-10 * time.Second), now.Add(-time.Hour), true},
		{"server start just inside the window", now.Add(-herdrStartGrace + 5*time.Second), now.Add(-time.Hour), true},
		{"server start just past the window", now.Add(-herdrStartGrace - 5*time.Second), now.Add(-time.Hour), false},
		{"seat written after the server start", now.Add(-10 * time.Second), now.Add(-5 * time.Second), false},
		{"socket file unreadable", time.Time{}, now.Add(-time.Hour), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
			if !tc.serverStarted.IsZero() {
				must(t, os.WriteFile(socket, nil, 0o600))
				must(t, os.Chtimes(socket, tc.serverStarted, tc.serverStarted))
			}
			seat := fleetdb.Seat{SeatID: "seat-restored", HerdrSocket: socket, UpdatedAt: tc.seatWritten.Unix()}
			if got := HerdrRestorePending(seat); got != tc.want {
				t.Fatalf("HerdrRestorePending(server started %s, seat written %s) = %t, want %t (socket %s)",
					tc.serverStarted, tc.seatWritten, got, tc.want, socket)
			}
		})
	}
}
