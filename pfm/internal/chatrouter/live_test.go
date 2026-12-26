package chatrouter

import "testing"

// A chat crosschat does not hold running is unknown, never idle.
func TestLiveReadingBusyAndWaiting(t *testing.T) {
	reading := LiveReading{States: map[string]string{"b": stateBusy, "w": stateWaiting}}
	for _, row := range []struct {
		session              string
		busy, known, waiting bool
	}{
		{session: "b", busy: true, known: true},
		{session: "w", known: true, waiting: true},
		{session: "gone"},
	} {
		busy, known := reading.Busy(row.session)
		if busy != row.busy || known != row.known || reading.Waiting(row.session) != row.waiting {
			t.Errorf("%s: busy %t known %t waiting %t, want %t %t %t",
				row.session, busy, known, reading.Waiting(row.session), row.busy, row.known, row.waiting)
		}
	}
}
