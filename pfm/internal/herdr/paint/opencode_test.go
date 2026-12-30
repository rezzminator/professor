package paint

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// openCodeWindowRig is a painter over one Herdr pane and one OpenCode store.
type openCodeWindowRig struct {
	provider *herdrTabProvider
	pane     *herdr.TabPane
	rows     *[]compose.Row
	warn     *bytes.Buffer
	root     string
}

func newOpenCodeWindowRig(t *testing.T) openCodeWindowRig {
	t.Helper()
	root := t.TempDir()
	db := got(sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root)))(t)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	must(t, last2(db.Exec(
		`CREATE TABLE session(id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT);`+
			`INSERT INTO session VALUES('ses_lab',NULL,'LAB','/work',1,5),('ses_labber',NULL,'LABBER','/work',1,4),`+
			`('ses_sub','ses_lab','Read docs (@general subagent)','/work',1,9),`+
			`('ses_deep','ses_sub','Read more (@explore subagent)','/work',1,9),`+
			`('ses_new',NULL,'New session - 2026-10-16T01:02:03.456Z','/work',1,8),`+
			`('ses_newsub','ses_new','Look (@general subagent)','/work',1,8),`+
			`('ses_twin_there',NULL,'Twin','/there',1,9),('ses_twin_here',NULL,'Twin','/work',1,2),`+
			`('ses_long',NULL,?,'/work',1,3);`, strings.Repeat("long", 10)+" title",
	)))
	focused := true
	pane := &herdr.TabPane{
		Pane: "w1:p1", Terminal: "term1", Workspace: "w1", Tab: "w1:t1", Focused: &focused,
		Revision: 1, State: "idle", Agent: "opencode", Directory: "/work",
	}
	panes := func(context.Context, string) ([]herdr.TabPane, error) { return []herdr.TabPane{*pane}, nil }
	rows, warn := &[]compose.Row{}, &bytes.Buffer{}
	provider := &herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) { return FleetScan{Rows: *rows}, nil },
		inspect: func(_ context.Context, c headless.Chat, _ time.Time) (headless.Status, error) {
			if !c.Live {
				return headless.Status{State: headless.StateDead}, nil
			}
			return headless.Status{State: "working"}, nil
		},
		views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			view := tabView(*pane, c.SeatID+":"+c.ID)
			if c.Name == "Ended" {
				view.State = headless.StateDead
			}
			return []herdr.TabDecoration{view}, nil
		},
		mode: func() (string, error) { return "emoji", nil }, warn: warn,
		windows: &openCodeWindows{panes: panes, roots: []string{t.TempDir(), root}, warn: warn},
		probe: &tabProbe{
			panes:      panes,
			foreground: func(context.Context, fleetdb.Seat) (bool, error) { return true, nil },
		},
	}
	return openCodeWindowRig{provider: provider, pane: pane, rows: rows, warn: warn, root: root}
}

// A chat pfm did not start: main session's name and Herdr's state; a user name beats the first title.
func TestOpenCodeWindowNamesItsTab(t *testing.T) {
	long := strings.Repeat("long", 10)
	type step struct {
		does, agent, title, status string
		name, user, state          string
	}
	untitled := step{"home screen", "opencode", "OpenCode", "idle", "New OpenCode chat", "", "idle"}
	lab := step{"OpenCode titles it", "opencode", "OC | LAB", "working", "LAB", "", "working"}
	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"titled, switched, ended, started again", []step{
			untitled, lab,
			{"another session", "opencode", "OC | LABBER", "blocked", "LABBER", "LABBER", "blocked"},
			{"back home", "opencode", "OpenCode", "idle", "New OpenCode chat", "LABBER", "idle"},
			{"OpenCode clears its title as it exits", "opencode", "", "idle", "New OpenCode chat", "LABBER", "idle"},
			{"the shell is back", "", "~/work", "unknown", "New OpenCode chat", "LABBER", "dead"},
			{"still the shell", "", "~/work", "unknown", "New OpenCode chat", "LABBER", "dead"},
			{"started again", "opencode", "OC | LAB", "done", "LAB", "LAB", "done"},
			{"another engine takes the pane", "claude", "* LAB", "idle", "", "", ""},
			{"and leaves", "", "", "unknown", "", "", ""},
		}},
		{"a sub-agent's session shows its main one", []step{
			{"first seen in the sub-agent", "opencode", "OC | Read more (@explore subagent)", "working", "LAB", "", "working"},
			{"one level up", "opencode", "OC | Read docs (@general subagent)", "working", "LAB", "", "working"},
			{"an untitled chat's", "opencode", "OC | Look (@general subagent)", "working", "New OpenCode chat", "", "working"},
		}},
		{"a cut title is whole", []step{
			{"past 40", "opencode", "OC | " + long[:37] + "...", "idle", long + " title", "", "idle"},
		}},
		{"twins", []step{{"the pane's directory", "opencode", "OC | Twin", "idle", "Twin", "", "idle"}}},
		{"no session of the store", []step{
			{"a sub-agent never names a tab", "opencode", "OC | Gone (@general subagent)", "idle", "", "", ""},
			{"another store's chat", "opencode", "OC | Elsewhere", "idle", "Elsewhere", "", "idle"},
			lab,
			{"a plugin's screen", "opencode", "OC | goal", "idle", "LAB", "", "idle"},
		}},
		{"nothing said yet", []step{{"booting", "opencode", "", "unknown", "", "", ""}}},
		{"another engine", []step{{"claude", "claude", "OC | LAB", "idle", "", "", ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newOpenCodeWindowRig(t)
			for at, step := range tc.steps {
				rig.pane.Agent, rig.pane.Title, rig.pane.State = step.agent, step.title, step.status
				// The probe alone, no hook and no new revision, sees each step.
				if changed, err := rig.provider.changed(context.Background(), "endpoint"); err != nil ||
					changed != (at == 0 || tc.steps[at-1] != step && step.does != "still the shell") {
					t.Fatalf("%s: changed = %t, %v", step.does, changed, err)
				}
				got, err := rig.provider.tabs(context.Background(), "endpoint", at == 0)
				if err != nil {
					t.Fatalf("%s: %v", step.does, err)
				}
				if step.name == "" {
					if len(got) != 0 {
						t.Fatalf("%s: tabs = %+v, want none", step.does, got)
					}
					continue
				}
				if len(got) != 1 || got[0].Name != step.name || got[0].UserName != step.user || !got[0].UserKnown ||
					got[0].State != step.state || got[0].Mode != "emoji" || !got[0].SoleNamer ||
					got[0].Identity != "opencode:term1" || got[0].Tab != "w1:t1" || got[0].AgentStatus != step.status {
					t.Fatalf("%s: tabs = %+v, want %+v", step.does, got, step)
				}
			}
			if rig.warn.Len() != 0 {
				t.Fatalf("warnings = %q, want none", rig.warn)
			}
		})
	}
}

// A rename in OpenCode is the user's, whether the shown title changes or only its part past the cut.
func TestOpenCodeWindowFollowsARename(t *testing.T) {
	rig := newOpenCodeWindowRig(t)
	ctx := context.Background()
	db := got(sqlitedb.OpenStore(ctx, index.OpenCodeStorePath(rig.root)))(t)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	long := strings.Repeat("long", 10)
	for _, step := range []struct{ stored, shown, user string }{
		{"LAB", "LAB", ""},
		{"Mine", "Mine", "Mine"},
		{long + " one", long[:37] + "...", long + " one"},
		{long + " two", long[:37] + "...", long + " two"},
	} {
		must(t, last2(db.Exec(`UPDATE session SET title=? WHERE id='ses_lab'`, step.stored)))
		must(t, last2(db.Exec(`DELETE FROM session WHERE id='ses_long'`)))
		rig.pane.Title = "OC | " + step.shown
		got, err := rig.provider.tabs(ctx, "endpoint", true)
		if err != nil || len(got) != 1 || got[0].Name != step.stored || got[0].UserName != step.user {
			t.Fatalf(
				"stored %q: tabs = %+v, %v; want the name %q, the user's %q",
				step.stored,
				got,
				err,
				step.stored,
				step.user,
			)
		}
	}
}

// A pfm chat keeps its name on its own session, follows a switch; a dead seat's rerun is a new window.
func TestOpenCodeWindowOfANativeSeat(t *testing.T) {
	for _, tc := range []struct {
		does, row, title, want, state string
		live                          bool
	}{
		{"its own session under the seat's name", "Seat name", "OC | LAB", "Seat name", "working", true},
		{"its sub-agent's session", "Seat name", "OC | Read docs (@general subagent)", "Seat name", "working", true},
		{"another session", "Seat name", "OC | LABBER", "LABBER", "working", true},
		{"no title yet", "Seat name", "OpenCode", "Seat name", "working", true},
		{"a dead seat's pane running OpenCode again", "Ended", "OC | LABBER", "LABBER", "idle", false},
	} {
		rig := newOpenCodeWindowRig(t)
		kind := compose.LiveOpenCode
		if !tc.live {
			kind = compose.ResumeOpenCode
		}
		*rig.rows = []compose.Row{
			{
				Backend: "herdr",
				SeatID:  "seat1",
				ID:      "ses_lab",
				Socket:  "endpoint",
				PaneID:  "w1:p1",
				Name:    tc.row,
				Kind:    kind,
			},
		}
		rig.pane.Title = tc.title
		for range 2 { // a second, partial read draws the same
			got, err := rig.provider.tabs(context.Background(), "endpoint", true)
			if err != nil || len(got) != 1 || got[0].Name != tc.want || got[0].State != tc.state {
				t.Fatalf("%s: tabs = %+v, %v; want %q %s", tc.does, got, err, tc.want, tc.state)
			}
		}
	}
}

// OpenCode typed where a chat just quit is a new window at once, despite a fleet read naming the old.
func TestOpenCodeWindowAfterASeatQuit(t *testing.T) {
	rig, ctx := newOpenCodeWindowRig(t), context.Background()
	*rig.rows = []compose.Row{{
		Backend: "herdr", SeatID: "seat1", ID: "ses_lab", Socket: "endpoint", PaneID: "w1:p1",
		Name: "Seat name", Kind: compose.LiveOpenCode,
	}}
	rig.pane.Title = "OC | LAB"
	if got, err := rig.provider.tabs(ctx, "endpoint", true); err != nil || len(got) != 1 || got[0].Name != "Seat name" {
		t.Fatalf("the seat: tabs = %+v, %v", got, err)
	}
	*rig.rows = nil
	for _, step := range []struct{ agent, title, want string }{{"", "", ""}, {"opencode", "OC | LABBER", "LABBER"}} {
		rig.pane.Agent, rig.pane.Title = step.agent, step.title
		if changed, err := rig.provider.changed(ctx, "endpoint"); err != nil || !changed {
			t.Fatalf("agent %q: changed = %t, %v", step.agent, changed, err)
		}
		got, err := rig.provider.tabs(ctx, "endpoint", false)
		if err != nil || len(got) != min(len(step.want), 1) || len(got) == 1 && got[0].Name != step.want {
			t.Fatalf("agent %q: tabs = %+v, %v; want %q", step.agent, got, err, step.want)
		}
	}
}

func TestProveHandStartedPaneAdmitsOnlyARunningEngine(t *testing.T) {
	unproved, noFleet := errors.New("unproved"), errors.Join(herdr.ErrNotFleetPane, errors.New("no owner"))
	for _, tc := range []struct {
		does        string
		proof, read error
		runs        string
		want        error
	}{
		{"a proved chat", nil, nil, "", nil},
		{"a read that failed", unproved, nil, "ox", unproved},
		{"OpenCode typed by hand", noFleet, nil, "ox", nil},
		{"omp typed by hand", noFleet, nil, "om", nil},
		{"a shell", noFleet, nil, "", noFleet},
		{"an unreadable foreground", noFleet, errors.New("stalled"), "ox", noFleet},
	} {
		got := proveHandStartedPane(context.Background(), tc.proof, "endpoint", "w1:p1",
			func(_ context.Context, seat fleetdb.Seat) (bool, error) {
				if seat.HerdrSocket != "endpoint" || seat.HerdrPane != "w1:p1" {
					t.Errorf("%s: asked for %+v", tc.does, seat)
				}
				return seat.Engine == tc.runs, tc.read
			})
		if got != tc.want {
			t.Errorf("%s: proof = %v, want %v", tc.does, got, tc.want)
		}
	}
}

// An unreadable store never costs the tab its name; an unreadable pane list fails, never empties tabs.
func TestOpenCodeWindowReadFailures(t *testing.T) {
	rig := newOpenCodeWindowRig(t)
	broken := t.TempDir()
	testjail.DatabaseFiles(t, broken)
	must(t, os.WriteFile(index.OpenCodeStorePath(broken), []byte("not a database\n"), 0o600))
	rig.provider.windows.roots = []string{broken}
	rig.pane.Title = "OC | LAB"
	got, err := rig.provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 1 || got[0].Name != "LAB" {
		t.Fatalf("unreadable store: tabs = %+v, %v; want LAB", got, err)
	}
	if !strings.HasPrefix(rig.warn.String(), "Herdr tab title of OpenCode pane w1:p1: ") {
		t.Fatalf("unreadable store named %q", rig.warn)
	}
	// The painter's shutdown cutting the read short is an INFO row; a deadline stays an error row.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired := testwait.Expired()
	rig.provider.windows.roots = []string{rig.root}
	for _, row := range []struct {
		terminal string
		ctx      context.Context
		cause    error
		shutdown bool
	}{
		{"cancelled", cancelled, context.Canceled, true},
		{"expired", expired, context.DeadlineExceeded, false},
	} {
		errorRows, infoRows := &bytes.Buffer{}, &bytes.Buffer{}
		rig.provider.windows.warn = &tickWarnings{out: errorRows, info: infoRows}
		rig.pane.Terminal = row.terminal
		got, err := rig.provider.tabs(row.ctx, "endpoint", true)
		if err != nil || len(got) != 1 || got[0].Name != "LAB" {
			t.Fatalf("%s read: tabs = %+v, %v; want LAB", row.terminal, got, err)
		}
		want, silent := errorRows, infoRows
		if row.shutdown {
			want, silent = infoRows, errorRows
		}
		wantRow := "Herdr tab title of OpenCode pane w1:p1: read opencode store " +
			index.OpenCodeStorePath(rig.root) + ": read opencode store tables: " + row.cause.Error() + "\n"
		if want.String() != wantRow || silent.Len() != 0 {
			t.Fatalf("%s read: errors=%q info=%q, want %q", row.terminal, errorRows, infoRows, wantRow)
		}
	}
	rig.provider.windows.roots, rig.provider.windows.warn = []string{broken}, rig.warn
	rig.pane.Terminal, rig.pane.Title = "term2", "OC | "+strings.Repeat("long", 10)[:37]+"..."
	if got, err := rig.provider.tabs(context.Background(), "endpoint", true); err != nil || len(got) != 0 {
		t.Fatalf("unreadable store, a cut title: tabs = %+v, %v; want none", got, err)
	}
	refused := errors.New("refused")
	rig.provider.windows.panes = func(context.Context, string) ([]herdr.TabPane, error) { return nil, refused }
	if got, err := rig.provider.tabs(context.Background(), "endpoint", true); !errors.Is(err, refused) || got != nil {
		t.Fatalf("unreadable panes: tabs = %+v, %v; want the refusal", got, err)
	}
}

// A seat's window whose title is blank for one read keeps the session it showed, so the next one is the user's.
func TestOpenCodeWindowKeepsItsSessionThroughABlankTitle(t *testing.T) {
	rig := newOpenCodeWindowRig(t)
	*rig.rows = []compose.Row{{
		Backend: "herdr", SeatID: "seat1", ID: "ses_lab", Socket: "endpoint", PaneID: "w1:p1",
		Name: "Seat name", Kind: compose.LiveOpenCode,
	}}
	for _, title := range []string{"OC | LAB", "", "OC | LABBER"} {
		rig.pane.Title = title
		must(t, last2(rig.provider.tabs(context.Background(), "endpoint", true)))
	}
	if got := rig.provider.windows.last["term1"].userName; got != "LABBER" {
		t.Fatalf("the user's own title after a blank read = %q, want LABBER", got)
	}
}
