package compose

import (
	"errors"
	"testing"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const ompTestSocket = "om-1700000000-42-7"

func ompFixture() []store.OMPSession {
	orchard := testjail.Place("/work/orchard")
	return []store.OMPSession{
		{
			ID:             "titled",
			Path:           "/s/titled.jsonl",
			Size:           900,
			Title:          "Prune the pears",
			UserTitle:      true,
			Directory:      orchard,
			ParentID:       "untitled",
			FirstPrompt:    "hello",
			PromptCount:    3,
			AssistantCount: 2,
			TimeUpdatedMS:  9_000,
		},
		{
			ID:            "untitled",
			Path:          "/s/untitled.jsonl",
			Size:          700,
			Directory:     orchard,
			FirstPrompt:   "Which plums?",
			PromptCount:   1,
			TimeUpdatedMS: 8_000,
		},
		{ID: "unused", Path: "/s/unused.jsonl", Size: 300, Directory: orchard, TimeUpdatedMS: 7_000},
	}
}

func composeOMP(input Input) map[string]Row {
	rows := make(map[string]Row)
	composed := Compose(input).Rows
	for at := range composed {
		rows[RowKey(composed[at])] = composed[at]
	}
	return rows
}

func TestOMPSessionsAreResumableChats(t *testing.T) {
	rows := composeOMP(Input{OMPSessions: ompFixture()})
	if len(rows) != 2 {
		t.Fatalf("rows = %v, want the two chats with a prompt", rows)
	}
	row := rows["titled"]
	if got := row.GivenName(); got != "Prune the pears" {
		t.Errorf("titled given name = %q, want its title", got)
	}
	if row.Kind != ResumeOMP || row.Name != "Prune the pears" || row.UserName != row.Name || !row.UserNameKnown ||
		row.Project != "orchard" || row.CWD != testjail.Place("/work/orchard") || row.Path != "/s/titled.jsonl" ||
		row.Size != 900 || row.PromptCount != 3 || row.AssistantCount != 2 || row.ActivityNS != 9*int64(time.Second) {
		t.Errorf("titled = %+v", row)
	}
	if row := rows["untitled"]; row.Name != "Which plums?" || row.UserName != "" || row.GivenName() != "" {
		t.Errorf("untitled = %+v, want its first prompt shown and no given name", row)
	}
	if all := composeOMP(Input{OMPSessions: ompFixture(), Options: Options{View: AllView}}); len(all) != 3 {
		t.Errorf("the all view lists %d, want the unused chat too", len(all))
	}
	killed := Input{OMPSessions: ompFixture(), Killed: []store.Killed{{ID: "titled"}}}
	if output := Compose(killed); len(output.Rows) != 1 || output.KilledCount != 1 || output.SuppressedCount != 1 {
		t.Errorf("after a kill: %+v", output)
	}
}

// A damaged session is listed, its reason on the row, whatever its counts.
func TestADamagedOMPSessionIsARowThatSaysSo(t *testing.T) {
	rows := composeOMP(Input{OMPSessions: []store.OMPSession{{ID: "torn", Path: "/s/torn.jsonl", Fault: "no header"}}})
	row, listed := rows["torn"]
	if !listed || row.Name != "torn" || row.GivenName() != "" ||
		row.BackendError != "OMP ERROR /s/torn.jsonl: no header" {
		t.Fatalf("rows = %+v, want the damaged chat with its fault", rows)
	}
}

func TestALiveOMPSeatIsOneLiveRow(t *testing.T) {
	for _, test := range []struct {
		name, session, id, title string
		prompts                  int64
		given                    string
	}{
		{"an indexed session", "titled", "titled", "Prune the pears", 3, "Prune the pears"},
		{"a session with no file yet", "fresh", "fresh", NewOMPName, 0, ""},
		{"an unknown session", "", ompTestSocket, ompTestSocket, 0, ""},
	} {
		input := Input{
			OMPSessions: ompFixture(),
			Snapshot: gather.Snapshot{
				Panes: []gather.ProbePane{
					{Socket: ompTestSocket, PaneID: "%0", PID: 100, SessionName: "s", WindowName: "w", Attached: true},
				},
				OMP: []gather.LiveOMP{
					{
						Socket:    ompTestSocket,
						PaneID:    "%0",
						PID:       101,
						PanePID:   100,
						CWD:       testjail.Place("/work/orchard"),
						SessionID: test.session,
					},
					{Socket: "om-1-1-1", PaneID: "%9", SessionID: "untitled"}, // its pane is gone
				},
			},
			// A kill written on the socket names an address, never a chat.
			Killed: []store.Killed{{ID: ompTestSocket}},
		}
		rows := composeOMP(input)
		row, found := rows[test.id]
		if !found ||
			row.Kind != LiveOMP ||
			row.Name != test.title ||
			row.GivenName() != test.given ||
			row.PromptCount != test.prompts ||
			row.Socket != ompTestSocket ||
			row.PaneID != "%0" ||
			row.PanePIDs[0] != 100 ||
			!row.Attached ||
			row.Killed ||
			row.Project != "orchard" ||
			row.ActivityNS == 0 {
			t.Errorf("%s: row = %+v, found %t", test.name, row, found)
		}
		if resumed := rows["untitled"]; resumed.Kind != ResumeOMP {
			t.Errorf("%s: a session whose pane is gone is %s, want resumable", test.name, resumed.Kind)
		}
	}
}

// The cache an omp chat was started with is on its row, live and stored; one started with no choice shows none.
func TestOMPRowsCarryTheirCacheChoice(t *testing.T) {
	launch := func(id string, long, short bool) fleetdb.Launch {
		return fleetdb.Launch{SessionID: id, Engine: pfmengine.OMP, Account: 1, Cache1H: long, Cache5M: short}
	}
	pane := func(socket, id string) (gather.ProbePane, gather.LiveOMP) {
		return gather.ProbePane{Socket: socket, PaneID: "%0", PID: 1},
			gather.LiveOMP{Socket: socket, PaneID: "%0", PID: 2, PanePID: 1, SessionID: id}
	}
	titled, titledSeat := pane("om-1-1-1", "titled")
	fresh, freshSeat := pane("om-1-1-2", "fresh")
	rows := composeOMP(Input{
		OMPSessions: ompFixture(), Options: Options{View: AllView},
		Launches: composeLaunches(
			t, launch("titled", true, false), launch("fresh", false, true), launch("untitled", false, true),
			launch("unused", false, false), launch("native", true, false),
		),
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{titled, fresh}, OMP: []gather.LiveOMP{titledSeat, freshSeat},
		},
		HerdrSeats: []gather.HerdrSeat{{Seat: fleetdb.Seat{
			SeatID: "seat", Backend: herdrBackend, Engine: "om", State: seatLive, SessionID: "native",
			HerdrSocket: "/h.sock", HerdrPane: "p",
		}}},
	})
	for id, want := range map[string]struct {
		kind        Kind
		long, short bool
	}{
		"titled": {LiveOMP, true, false}, "fresh": {LiveOMP, false, true}, "native": {LiveOMP, true, false},
		"untitled": {ResumeOMP, false, true}, "unused": {ResumeOMP, false, false},
	} {
		row := rows[id]
		if row.Kind != want.kind || row.C1H != want.long || row.C5M != want.short || row.Account != 0 {
			t.Errorf("%s = %s, 1h %t, 5m %t, account %d; want %+v and no account",
				id, row.Kind, row.C1H, row.C5M, row.Account, want)
		}
	}
	several := composeOMP(Input{
		OMPSessions: ompFixture(), Options: Options{OMPAccountIDs: []int{1, 2}},
		Launches: composeLaunches(t, fleetdb.Launch{SessionID: "titled", Engine: pfmengine.OMP, Account: 2}),
	})
	if several["titled"].Account != 2 || several["untitled"].Account != 0 {
		t.Errorf("beside a second account the chats are on %d and %d, want 2 and, unrecorded, none",
			several["titled"].Account, several["untitled"].Account)
	}
	unread := composeOMP(Input{OMPSessions: ompFixture(), LaunchError: errors.New("unreadable pfm.db")})
	if row := unread["titled"]; !row.LaunchUnread || row.C1H || row.C5M {
		t.Errorf("with no launch readable: %+v, want the warning and no choice", row)
	}
}

func TestHerdrOMPSeats(t *testing.T) {
	seat := func(id, state string) gather.HerdrSeat {
		return gather.HerdrSeat{Seat: fleetdb.Seat{
			SeatID:      "seat-" + id,
			Backend:     herdrBackend,
			Engine:      "om",
			State:       state,
			SessionID:   id,
			HerdrSocket: "/h.sock",
			HerdrPane:   id,
		}}
	}
	rows := composeOMP(Input{
		OMPSessions: ompFixture(),
		HerdrSeats: []gather.HerdrSeat{
			seat("titled", seatLive),
			seat("untitled", seatLost),
			seat("never-saved", seatLost),
		},
	})
	if row := rows["titled"]; row.Kind != LiveOMP || row.Name != "Prune the pears" || row.Backend != herdrBackend {
		t.Errorf("live seat = %+v", row)
	}
	if row := rows["untitled"]; row.Kind != ResumeOMP || row.SeatID != "seat-untitled" {
		t.Errorf("lost seat = %+v, want its saved chat to resume", row)
	}
	if row, found := rows["never-saved"]; found {
		t.Errorf("a lost seat with nothing saved = %+v, want no row", row)
	}
}
