package gather

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestHerdrLookAsksEachServerOnce: the seats of one listing are proved from one
// pane.list of their server, and a seat that look does not show, its pane born
// or moved since, is proved again as Herdr stands now; a server whose listing
// names two panes alike proves nothing, and says so.
func TestHerdrLookAsksEachServerOnce(t *testing.T) {
	const listed = `{"type":"pane_list","panes":[` +
		`{"pane_id":"w1:p1","workspace_id":"w1","terminal_id":"its-terminal","cwd":"/jail/chat"}]}`
	pane := strings.TrimSuffix(strings.TrimPrefix(listed, `{"type":"pane_list","panes":[`), `]}`)
	const proved = "w1:p1 live owned=true <nil>"
	for _, test := range []struct {
		name   string
		look   string // what the look read before, "" for nothing yet
		server string
		want   string
		calls  int32 // what the three proofs cost
	}{
		{"one pane.list, then each pane's processes", "", listed, proved, 1 + 3},
		{"a pane born after the look", `{"type":"pane_list","panes":[]}`, listed, proved, 3 * 2},
		{
			"two panes under one name", "", `{"type":"pane_list","panes":[` + pane + `,` + pane + `]}`,
			"w1:p1 live owned=false prove seat chat ownership: pane.list: malformed or duplicate pane identity", 1 + 3,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, values := context.Background(), paths.Values{StateDB: filepath.Join(t.TempDir(), "pfm.db")}
			db := fleetdb.OpenSharedState(ctx, values)
			defer func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			}()
			socket, calls := herdrOwnershipSocket(t, `{"result":`+test.server+`}`, "w1:p1")
			seat := fleetdb.Seat{
				SeatID:          "chat",
				SessionID:       "chat",
				Engine:          "cc",
				Backend:         "herdr",
				State:           "live",
				HerdrSocket:     socket,
				HerdrPane:       "w1:p1",
				HerdrWorkspace:  "w1",
				HerdrTerminalID: "its-terminal",
				SeatHostPID:     20,
				SeatHostStart:   9,
			}
			if err := db.PutSeat(ctx, seat); err != nil {
				t.Fatal(err)
			}
			look := NewHerdrLook(db, values)
			look.proc = &fakeProcFS{processes: map[int]fakeProcess{
				10: {stat: ProcStat{ParentPID: 1, StartTime: 3}},
				20: {
					cmdline: []string{"pfm", "internal", "seat-host", "chat"},
					stat:    ProcStat{ParentPID: 10, StartTime: 9},
				},
			}}
			if test.look != "" {
				before := herdrListingFixture(t, test.look)
				look.listings[socket] = func() *herdrListing { return before }
			}
			for range 3 {
				proved, owned, err := look.Resolve(ctx, seat)
				if got := fmt.Sprintf(
					"%s %s owned=%t %v",
					proved.HerdrPane,
					proved.State,
					owned,
					err,
				); got != test.want {
					t.Fatalf("Resolve() = %q, want %q", got, test.want)
				}
			}
			if got := calls.Load(); got != test.calls {
				t.Fatalf("three proofs asked Herdr %d times, want %d", got, test.calls)
			}
		})
	}
}
