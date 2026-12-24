package fleet

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A window the user opened by typing opencode is a live row of the chat it
// shows, in the place of that chat's dead seat; a live seat's own pane is its
// seat's row alone. No server is no window, a server that fails is said.
func TestHandOpenedOpenCodeWindowsAreLiveRows(t *testing.T) {
	root := filepath.Join(testjail.Fleet(t), "opencode")
	t.Setenv(paths.EnvOpenCodeRoot, root)
	values, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := sqlitedb.OpenStore(ctx, index.OpenCodeStorePath(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := db.Exec(`CREATE TABLE project(id,worktree);
CREATE TABLE session(id TEXT,project_id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT,time_archived INT);
CREATE TABLE message(id,session_id,time_created INT,time_updated INT,data TEXT);
CREATE TABLE part(id,message_id,session_id,time_created INT,time_updated INT,data TEXT);
INSERT INTO session VALUES('ses_a','p',NULL,'ATTIC','/work',1,2,NULL),('ses_b','p',NULL,'BARN','/work',1,1,NULL)`); err != nil {
		t.Fatal(err)
	}
	socket := nativePaneServer(
		t,
		map[string]string{"w1:p1": "OC | ATTIC", "w1:p2": "OC | BARN", "w1:p3": "OC | elsewhere"},
	)
	seat := func(id, state, session, socket string) gather.HerdrSeat {
		return gather.HerdrSeat{Seat: fleetdb.Seat{
			SeatID: id, State: state, SessionID: session, Engine: "ox", Backend: "herdr",
			HerdrSocket: socket, HerdrPane: "w1:p2",
		}}
	}
	window := gather.HerdrSeat{CWD: testjail.Place("/jail/") + "OC | ATTIC", Seat: fleetdb.Seat{
		State: "live", SessionID: "ses_a", Engine: "ox", Backend: "herdr",
		HerdrSocket: socket, HerdrPane: "w1:p1", HerdrWorkspace: "w1",
	}}
	barn := window
	barn.CWD, barn.Seat.SessionID, barn.Seat.HerdrPane = testjail.Place("/jail/")+"OC | BARN", "ses_b", "w1:p2"
	owner, elsewhere := seat("owner", "live", "ses_b", socket), seat("elsewhere", "live", "ses_c", "/another.sock")
	for _, tc := range []struct {
		name, socket string
		seats, want  []gather.HerdrSeat
		failed       bool
	}{
		{
			name: "beside the live seat of a pane", socket: socket,
			seats: []gather.HerdrSeat{owner}, want: []gather.HerdrSeat{owner, window},
		},
		{
			name: "in the place of the chat's dead seat", socket: socket,
			seats: []gather.HerdrSeat{owner, seat("old", "lost", "ses_a", socket)}, want: []gather.HerdrSeat{owner, window},
		},
		{
			name: "a seat of another server owns no pane here", socket: socket,
			seats: []gather.HerdrSeat{elsewhere}, want: []gather.HerdrSeat{elsewhere, window, barn},
		},
		{
			name: "no server", socket: socket + ".gone",
			seats: []gather.HerdrSeat{owner}, want: []gather.HerdrSeat{owner},
		},
		{
			name: "a server that cannot be asked", socket: "/" + strings.Repeat("long", 64),
			seats: []gather.HerdrSeat{owner}, want: []gather.HerdrSeat{owner}, failed: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HERDR_SOCKET_PATH", tc.socket)
			got, err := withOpenCodeWindows(ctx, values, tc.seats)
			if (err != nil) != tc.failed {
				t.Fatalf("error = %v, want one: %t", err, tc.failed)
			}
			byPane := map[string]gather.HerdrSeat{}
			for _, row := range got {
				byPane[row.Seat.SeatID+row.Seat.SessionID] = row
			}
			want := map[string]gather.HerdrSeat{}
			for _, row := range tc.want {
				want[row.Seat.SeatID+row.Seat.SessionID] = row
			}
			if len(got) != len(tc.want) || !reflect.DeepEqual(byPane, want) {
				t.Errorf("rows = %+v, want %+v", got, tc.want)
			}
		})
	}
}
