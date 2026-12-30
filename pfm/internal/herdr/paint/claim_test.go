package paint

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	ompFirst  = "019f0000-0000-7000-8000-00000000000a"
	ompSecond = "019f0000-0000-7000-8000-00000000000b"
)

func ompClaim(root, id string) []byte {
	file := filepath.Join(root, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_"+id+".jsonl")
	return fmt.Appendf(nil, `{"source":"herdr:omp","agent":"omp","kind":"path","value":%q}`, file)
}

// The tab of an omp pane is painted for the chat whose session file Herdr names, before that file exists, and
// after /new although only a read-only scan has seen the new chat. A pane naming another chat, or a file pfm does
// not know, is left untouched.
func TestOMPTabFollowsTheSessionFileHerdrNames(t *testing.T) {
	testjail.Fleet(t)
	values := got(paths.Resolve())(t)
	root := t.TempDir()
	values.Roots = map[pfmengine.ID][]string{pfmengine.OMP: {root}}
	ctx := context.Background()
	db := fleetdb.OpenSharedState(ctx, values)
	must(t, db.PutSeat(ctx, fleetdb.Seat{
		SeatID: "seat1", SessionID: ompFirst, Engine: "om", Backend: "herdr", HerdrSocket: "endpoint",
		HerdrPane: "w1:p1", HerdrWorkspace: "w1", HerdrTerminalID: "term1", State: "live",
	}))
	must(t, db.Close())
	for _, tc := range []struct {
		name, seat, chat string
		claim            []byte
		views            int
		fails            bool
	}{
		{name: "its own chat, no file yet", seat: "seat1", chat: ompFirst, claim: ompClaim(root, ompFirst), views: 1},
		{name: "the chat /new began", seat: "seat1", chat: ompSecond, claim: ompClaim(root, ompSecond), views: 1},
		{name: "another chat", seat: "seat1", chat: ompFirst, claim: ompClaim(root, ompSecond)},
		{name: "a file of no chat pfm knows", seat: "seat1", chat: ompFirst, claim: ompClaim("/elsewhere", ompFirst), fails: true},
		{name: "typed by hand", chat: ompSecond, claim: ompClaim(root, ompSecond), views: 1},
		{name: "typed by hand, another chat", chat: ompFirst, claim: ompClaim(root, ompSecond)},
		{name: "typed by hand, unreported", chat: ompFirst},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runs, warnings := true, &bytes.Buffer{}
			reader := tabViewReader{
				runtime: &config.Runtime{Paths: values}, warn: warnings,
				prove: func(_ context.Context, seat fleetdb.Seat, _ paths.Values) (fleetdb.Seat, bool, error) {
					return seat, true, nil
				},
				engine: func(context.Context, fleetdb.Seat) (bool, error) { return runs, nil },
			}
			pane := herdr.TabPane{
				Pane: "w1:p1", Terminal: "term1", Tab: "w1:t1", Workspace: "w1", Agent: "omp", Session: tc.claim,
			}
			target := headless.Chat{
				ID: tc.chat, SeatID: tc.seat, Engine: pfmengine.OMP, Backend: "herdr", Socket: "endpoint",
				Pane: "w1:p1", Live: true,
			}
			views, err := reader.views(ctx, target, "endpoint", []herdr.TabPane{pane})
			if len(views) != tc.views || (err != nil) != tc.fails || warnings.Len() != 0 {
				t.Fatalf("views %+v, error %v, warnings %q; want %d views, an error %t",
					views, err, warnings, tc.views, tc.fails)
			}
			if tc.views == 0 {
				return
			}
			if valid, err := views[0].Validate(ctx); err != nil || !valid {
				t.Fatalf("a proved tab: valid %t, %v", valid, err)
			}
			if tc.seat != "" {
				return
			}
			runs = false
			if valid, err := views[0].Validate(ctx); err != nil || valid {
				t.Errorf("omp gone from the pane: valid %t, %v", valid, err)
			}
			// Ended: its row is a stored chat's, and Herdr dropped the pane's agent and session.
			pane.Agent, pane.Session = "", nil
			stored := headless.Chat{ID: tc.chat, Engine: pfmengine.OMP}
			ended, err := reader.views(ctx, stored, "endpoint", []herdr.TabPane{pane})
			if err != nil || len(ended) != 1 || !ended[0].Retained {
				t.Errorf("an ended hand-started chat's tab = %+v, %v; want its own, retained", ended, err)
			}
		})
	}
}
