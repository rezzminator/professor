package chatrouter

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// deliberateEnds: the end reasons of `end`, `kill` and `reload --new`; a chat pfm's restart ended stays listed.
var deliberateEnds = []string{stateEnded, keyKilled, "replaced"}

// lostSeats is the Herdr presence of each seat no running chat holds, by session id: the chat went with its
// pane or its server and never ended.
func lostSeats(held []fleetdb.Seat, running []listedFacts) map[string]string {
	lost := map[string]string{}
	for index := range held {
		seat := &held[index]
		if seat.Backend != spawn.BackendHerdr || seat.SessionID == "" || seat.EndPending {
			continue
		}
		state := "LOST" // a live seat too: nothing marked it before its server went
		if seat.State != "live" {
			state = strings.ToUpper(seat.State)
		}
		lost[seat.SessionID] = strings.TrimSpace(fmt.Sprintf("HERDR %s %s: %s", state, seat.HerdrSocket, seat.LostNote))
	}
	for index := range running {
		if running[index].State != stateEnded {
			delete(lost, running[index].SessionID)
		}
	}
	return lost
}
