package paint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestHerdrTabProviderNativeAndMultipleTmuxViews(t *testing.T) {
	var inspected []string
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			return FleetScan{Rows: []compose.Row{
				{
					Backend:       "herdr",
					SeatID:        "seat",
					ID:            "s1",
					Socket:        "endpoint",
					PaneID:        "w1:p1",
					Name:          "Native",
					UserName:      "Native",
					UserNameKnown: true,
					Kind:          compose.LiveClaude,
				},
				{ID: "s2", Socket: "tmux", Name: "Tmux", Kind: compose.LiveClaude},
			}}, nil
		},
		inspect: func(_ context.Context, c headless.Chat, _ time.Time) (headless.Status, error) {
			inspected = append(inspected, c.ID)
			return headless.Status{State: "working"}, nil
		},
		views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			if c.Backend == "herdr" {
				return []herdr.TabDecoration{{Pane: c.Pane, Identity: "native"}}, nil
			}
			return []herdr.TabDecoration{{Pane: "w1:p2", Identity: "tmux"}, {Pane: "w1:p3", Identity: "tmux"}}, nil
		}, mode: func() (string, error) { return "emoji", nil }, warn: &bytes.Buffer{},
	}
	got, err := provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 3 || len(inspected) != 2 {
		t.Fatalf("tabs=%+v inspected=%v err=%v", got, inspected, err)
	}
	for _, d := range got {
		if d.State != "working" || d.Mode != "emoji" || d.Name == "" {
			t.Fatalf("decoration=%+v", d)
		}
		// The user's chat name rides along: the painter tells a /rename from an automatic name by it.
		want := map[string]string{"native": "Native", "tmux": ""}[d.Identity]
		if d.UserName != want || d.UserKnown != (d.Identity == "native") {
			t.Fatalf("decoration %s user name = %q (known %v), want %q", d.Identity, d.UserName, d.UserKnown, want)
		}
	}
}

func TestHerdrTabProviderMissedHooksAndNewPrompt(t *testing.T) {
	// Inspector alone rules status: no verdict cached by chat name, since errors and deaths need no hook.
	for _, tc := range []struct {
		name   string
		states []string
	}{
		{"error without idle hook", []string{"working", "error"}},
		{"tool failure continues", []string{"working", "working"}},
		{"abrupt death", []string{"working", "dead"}},
		{"new prompt outranks error", []string{"error", "working"}},
		{"replacement session", []string{"error", "idle"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			provider := herdrTabProvider{
				scan: func(context.Context) (FleetScan, error) {
					return FleetScan{
						Rows: []compose.Row{{ID: fmt.Sprint(i), Name: "Chat", Kind: compose.LiveClaude}},
					}, nil
				},
				inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
					return headless.Status{State: tc.states[i]}, nil
				},
				views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
					return []herdr.TabDecoration{{Pane: "w1:p1", Identity: c.ID}}, nil
				},
				mode: func() (string, error) { return "emoji", nil }, warn: &bytes.Buffer{},
			}
			for i = 0; i < len(tc.states); i++ {
				got, err := provider.tabs(context.Background(), "endpoint", true)
				if err != nil || len(got) != 1 || got[0].State != tc.states[i] || got[0].Identity != fmt.Sprint(i) {
					t.Fatalf("poll %d tabs=%+v err=%v", i, got, err)
				}
			}
		})
	}
}

func TestHerdrTabProviderNativeSeatKilledRow(t *testing.T) {
	// /clear kills the old row while its engine runs on: only the pane's liveness proof paints a native tab dead.
	for _, tc := range []struct {
		name       string
		killed     bool
		proof      string
		unreadable map[string]string
		want       string
	}{
		{"cleared conversation over a live engine", true, "", nil, headless.StateIdle},
		{"cleared conversation in an incomplete fleet scan", true, "", map[string]string{"s9": "locked"}, headless.StateIdle},
		{"killed chat whose engine is gone", true, headless.StateDead, nil, headless.StateDead},
		{"live chat over a live engine", false, "", nil, headless.StateIdle},
		{"live row whose engine is gone", false, headless.StateDead, nil, headless.StateDead},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := herdrTabProvider{
				scan: func(context.Context) (FleetScan, error) {
					return FleetScan{Rows: []compose.Row{{
						Backend: "herdr", ID: "s1", Socket: "endpoint", PaneID: "w1:p1",
						Name: "Chat", Kind: compose.LiveClaude, Killed: tc.killed,
					}}, Unreadable: tc.unreadable}, nil
				},
				inspect: func(_ context.Context, c headless.Chat, _ time.Time) (headless.Status, error) {
					if !c.Live {
						return headless.Status{State: headless.StateDead}, nil
					}
					return headless.Status{State: headless.StateIdle}, nil
				},
				views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
					return []herdr.TabDecoration{{Pane: "w1:p1", Identity: "seat:" + c.ID, State: tc.proof}}, nil
				},
				mode: func() (string, error) { return "emoji", nil }, warn: &bytes.Buffer{},
			}
			got, err := provider.tabs(context.Background(), "endpoint", true)
			if err != nil || len(got) != 1 || got[0].State != tc.want {
				t.Fatalf("tabs=%+v err=%v, want one tab in state %q", got, err, tc.want)
			}
		})
	}
}

func TestHerdrTabProviderReadFailureIsVisible(t *testing.T) {
	warnings := &bytes.Buffer{}
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			return FleetScan{Rows: []compose.Row{{ID: "s1", Name: "Chat", Kind: compose.LiveClaude}}}, nil
		},
		inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
			return headless.Status{}, fmt.Errorf("transcript denied")
		},
		views: func(context.Context, headless.Chat, string) ([]herdr.TabDecoration, error) {
			return []herdr.TabDecoration{{Pane: "w1:p1", Identity: "s1"}}, nil
		},
		mode: func() (string, error) { return "emoji", nil }, warn: warnings,
	}
	got, err := provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 1 || got[0].State != "unknown" ||
		warnings.String() != "Herdr tab status of s1: transcript denied\n" {
		t.Fatalf("tabs=%+v err=%v warnings=%s", got, err, warnings)
	}
	// Herdr stalling past its deadline is read afresh at the next tick: the tick writer's lifecycle side names it.
	info := &bytes.Buffer{}
	ticking := provider
	ticking.warn = &tickWarnings{out: warnings, info: info}
	ticking.inspect = func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
		return headless.Status{}, fmt.Errorf("read Herdr endpoint: %w",
			&net.OpError{Op: "read", Net: "unix", Err: os.ErrDeadlineExceeded})
	}
	if got, err := ticking.tabs(context.Background(), "endpoint", true); err != nil || len(got) != 1 ||
		warnings.String() != "Herdr tab status of s1: transcript denied\n" ||
		info.String() != "Herdr tab status of s1: read Herdr endpoint: read unix: i/o timeout\n" {
		t.Fatalf("stalled read: tabs=%+v err=%v warnings=%q info=%q", got, err, warnings, info)
	}
	// The painter's own shutdown cancelling a read is no reporter error.
	info.Reset()
	ticking.inspect = func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
		return headless.Status{}, fmt.Errorf("read fleet store: %w", context.Canceled)
	}
	if _, err := ticking.tabs(context.Background(), "endpoint", true); err != nil ||
		warnings.String() != "Herdr tab status of s1: transcript denied\n" ||
		info.String() != "Herdr tab status of s1: read fleet store: context canceled\n" {
		t.Fatalf("cancelled read: err=%v warnings=%q info=%q", err, warnings, info)
	}
	provider.scan = func(context.Context) (FleetScan, error) { return FleetScan{}, fmt.Errorf("fleet denied") }
	if _, err := provider.tabs(
		context.Background(),
		"endpoint",
		true,
	); err == nil ||
		err.Error() != "scan tab chats: fleet denied" {
		t.Fatalf("fleet failure=%v", err)
	}
}

// A startup failure goes to stderr and once to the log of the component that met it, never both.
func TestHerdrTabViewReaderUsesActualClientsAndGeneration(t *testing.T) {
	focused := false
	panes := []herdr.TabPane{
		{
			Pane:      "w1:p1",
			Terminal:  "term1",
			Tab:       "w1:t1",
			Workspace: "w1",
			Focused:   &focused,
			Session:   []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
		},
		{
			Pane:      "w2:p2",
			Terminal:  "term2",
			Tab:       "w2:t2",
			Workspace: "w2",
			Focused:   &focused,
			Session:   []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
		},
	}
	generation := `{"session_id":"s1","seq":1,"clients":{"10":{"pane":"stale","socket":"endpoint"}}}`
	warnings := &bytes.Buffer{}
	reader := tabViewReader{
		runtime: &config.Runtime{Paths: paths.Values{TmuxDir: "/fixture/tmux"}},
		tmux: func(_ context.Context, socket string, args ...string) (string, error) {
			if socket != "/fixture/tmux/tmux" {
				return "", fmt.Errorf("tmux -S %s %s: exit status 1", socket, args[0])
			}
			if args[0] == "list-clients" {
				return "10\nbogus\n13\n11\n12", nil
			}
			return generation, nil
		},
		warn: warnings,
		resolve: func(_ context.Context, pid int) (herdr.Location, bool, error) {
			switch pid {
			case 13:
				return herdr.Location{}, false, errors.New("read environ of 13: no such process")
			case 10:
				return herdr.Location{Socket: "endpoint", Pane: "w1:p1", Terminal: "term1"}, true, nil
			case 11:
				return herdr.Location{Socket: "endpoint", Pane: "w2:p2", Terminal: "term2"}, true, nil
			default:
				return herdr.Location{Socket: "other", Pane: "w1:p1", Terminal: "term1"}, true, nil
			}
		},
		bridge: func(_ context.Context, socket, pane string) (call.HerdrBridge, error) {
			if socket != "endpoint" {
				return call.HerdrBridge{}, fmt.Errorf("bridge asked on %s", socket)
			}
			return call.HerdrBridge{
				TmuxSocket: "/fixture/tmux/tmux",
				Session:    "Chat",
				ClientPID:  map[string]int{"w1:p1": 10, "w2:p2": 11}[pane],
			}, nil
		},
	}
	target := headless.Chat{ID: "s1", Live: true, Socket: "tmux", Session: "Chat"}
	got, err := reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(got) != 2 || got[0].Pane != "w1:p1" || got[1].Pane != "w2:p2" {
		t.Fatalf("actual views=%+v err=%v", got, err)
	}
	if want := "Herdr tab client \"bogus\" of s1 skipped: not a pid\n" +
		"Herdr tab client 13 of s1 skipped: read environ of 13: no such process\n"; warnings.String() != want {
		t.Fatalf("unreadable clients named %q, want %q", warnings.String(), want)
	}
	if valid, err := got[0].Validate(context.Background()); err != nil || !valid {
		t.Fatalf("current generation valid=%t err=%v", valid, err)
	}
	// A client mapping pfm cannot decode is rebuilt from the live clients, named.
	generation = `{"seq":`
	warnings.Reset()
	rebuilt, err := reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(rebuilt) != 2 || rebuilt[0].Pane != "w1:p1" || rebuilt[1].Pane != "w2:p2" {
		t.Fatalf("rebuilt views=%+v err=%v", rebuilt, err)
	}
	if want := "Herdr tab client mappings of s1 unreadable (unexpected end of JSON input); using the live clients\n" +
		"Herdr tab client \"bogus\" of s1 skipped: not a pid\n" +
		"Herdr tab client 13 of s1 skipped: read environ of 13: no such process\n"; warnings.String() != want {
		t.Fatalf("unreadable mapping named %q, want %q", warnings.String(), want)
	}
	generation = `{"session_id":"s2","seq":2}`
	if valid, err := got[0].Validate(context.Background()); err != nil || valid {
		t.Fatalf("replaced generation valid=%t err=%v", valid, err)
	}
	if got, err := reader.views(context.Background(), target, "endpoint", panes); err != nil || len(got) != 0 {
		t.Fatalf("replacement views=%+v err=%v", got, err)
	}
	// OpenCode's row names the session its window shows, before OpenCode reports the switch.
	switched := headless.Chat{ID: "s1", Live: true, Socket: "tmux", Session: "Chat", Engine: pfmengine.OpenCode}
	if got, err := reader.views(context.Background(), switched, "endpoint", panes); err != nil || len(got) != 2 {
		t.Fatalf("an OpenCode chat switched inside its window: views=%+v err=%v, want both clients", got, err)
	}
	noServer := headless.Chat{ID: "s3", Live: true, Session: "Chat"}
	if got, err := reader.views(context.Background(), noServer, "endpoint", panes); err != nil || len(got) != 0 {
		t.Fatalf("a live row with no tmux socket has no tab: views=%+v err=%v", got, err)
	}
	target.Live = false
	got, err = reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(got) != 2 {
		t.Fatalf("original retained dead views=%+v err=%v", got, err)
	}
	for i := range got {
		if !got[i].Retained || got[i].Validate != nil || got[i].Identity != "tmux:Chat:s1" {
			t.Fatalf("dead view %d must be retained, revalidated only by pfm's label record: %+v", i, got[i])
		}
	}
	panes[0].Terminal = "replacement"
	panes[1].Session = []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s2"}`)
	got, err = reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(got) != 0 {
		t.Fatalf("replacement retained old chat=%+v err=%v", got, err)
	}
	// An agent_session of a kind pfm does not know vetoes nothing: the terminal that proved the tab keeps it.
	panes[1].Session = []byte(`{"kind":"future","value":"s1"}`)
	warnings.Reset()
	got, err = reader.views(context.Background(), target, "endpoint", panes)
	if err != nil || len(got) != 1 || got[0].Pane != "w2:p2" || !got[0].Retained {
		t.Fatalf("unknown claim retained views=%+v err=%v", got, err)
	}
	if want := "Herdr tab w2:t2 of s1: unusable tab agent_session: unsupported kind \"future\"; the pane's terminal proves it\n"; warnings.String() != want {
		t.Fatalf("unknown claim named %q, want %q", warnings.String(), want)
	}
}

func TestHerdrTabSessionProducerForms(t *testing.T) {
	target := headless.Chat{ID: "s1", Path: "/fixture/session.jsonl"}
	for _, tc := range []struct {
		kind, value   string
		matches, fail bool
	}{
		{"id", "s1", true, false},
		{"id", "s2", false, false},
		{"path", target.Path, true, false},
		{"path", "/fixture/other.jsonl", false, false},
		{"future", "s1", false, true},
	} {
		t.Run(tc.kind+tc.value, func(t *testing.T) {
			body := fmt.Sprintf(`{"source":"pfm","agent":"claude","kind":%q,"value":%q}`, tc.kind, tc.value)
			matches, err := tabPaneSession(herdr.TabPane{Session: []byte(body)}, target, nil)
			if matches != tc.matches || (err != nil) != tc.fail {
				t.Fatalf("session=%s matches=%t err=%v", body, matches, err)
			}
		})
	}
	// Source and agent are labels: a session naming the chat matches without them.
	body := `{"kind":"id","value":"s1"}`
	if matches, err := tabPaneSession(herdr.TabPane{Session: []byte(body)}, target, nil); !matches || err != nil {
		t.Fatalf("unlabelled session=%s matches=%t err=%v, want a match", body, matches, err)
	}
}

// An unproved owner leaves that tab untouched and named, at discovery and final validation; others paint.
func TestHerdrTabNativeOwnershipProof(t *testing.T) {
	testjail.Fleet(t)
	values := got(paths.Resolve())(t)
	ctx := context.Background()
	db := fleetdb.OpenSharedState(ctx, values)
	if err := db.PutSeat(ctx, fleetdb.Seat{
		SeatID:         "seat1",
		SessionID:      "s1",
		Engine:         "cc",
		Backend:        "herdr",
		HerdrSocket:    "endpoint",
		HerdrPane:      "w1:p1",
		HerdrWorkspace: "w1",
		State:          "live",
	}); err != nil {
		t.Fatal(err)
	}
	must(t, db.Close())
	focused := false
	pane := herdr.TabPane{
		Pane:      "w1:p1",
		Terminal:  "term1",
		Tab:       "w1:t1",
		Workspace: "w1",
		Focused:   &focused,
		Session:   []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
	}
	target := headless.Chat{ID: "s1", SeatID: "seat1", Backend: "herdr", Socket: "endpoint", Pane: "w1:p1", Live: true}
	stall := &net.OpError{Op: "read", Net: "unix", Err: os.ErrDeadlineExceeded}
	for _, tc := range []struct {
		name          string
		owned, engine bool
		engineErr     error
		proof         error
		views         int
		state         string
		lifecycle     string // the INFO row an expected lifecycle outcome persists
	}{
		{"proved owner, engine in foreground", true, true, nil, nil, 1, "", ""},
		// A supervisor outlives an abruptly dead engine until it retires the seat.
		{"proved owner, engine gone", true, false, nil, nil, 1, "dead", ""},
		{"proved supervisor death", false, true, nil, nil, 1, "dead", ""},
		{"proved owner, foreground unavailable", true, false, errors.New("foreground evidence unavailable"), nil, 1, "unknown", ""},
		{"ownership unproved", false, true, nil, errors.New("seat seat1 supervisor ownership unproved"), 0, "", ""},
		// A gone engine never outranks an unproved supervisor (forecast C02): nothing is painted, never dead.
		{"ownership unproved, engine gone", false, false, nil, errors.New("seat seat1 supervisor ownership unproved"), 0, "", ""},
		// The seat's pane closed: the tab is left untouched, and that is no fault.
		{
			"pane closed", false, true, nil, fmt.Errorf("seat seat1 ownership unproved: %w", gather.ErrHerdrPaneAbsent), 0, "",
			"Herdr tab of s1 left untouched: seat seat1 ownership unproved: seat seat1 ownership unproved: terminal not present in pane.list",
		},
		// A pane a restarted server restored, its restored launch not started yet: no fault either.
		{
			"restored launch not started", false, true, nil, fmt.Errorf("seat seat1 %w", herdr.ErrSeatUnbound), 0, "",
			"Herdr tab of s1 left untouched: seat seat1 ownership unproved: seat seat1 supervisor ownership unproved",
		},
		// A deadline stall or a seat row changing mid-proof: read afresh next tick, no fault.
		{
			"Herdr stalled", false, true, nil, fmt.Errorf("seat seat1 prove pane.list: %w", stall), 0, "",
			"Herdr tab of s1 left untouched: seat seat1 ownership unproved: seat seat1 prove pane.list: read unix: i/o timeout",
		},
		{
			"seat changed under its proof", false, true, nil, fmt.Errorf("persist proved seat seat1: %w", herdr.ErrOwnershipStale), 0, "",
			"Herdr tab of s1 left untouched: seat seat1 ownership unproved: persist proved seat seat1: seat changed during its proof",
		},
		{
			"proved owner, foreground stalled", true, false, fmt.Errorf("read Herdr foreground processes: %w", stall), nil, 1, "unknown",
			"Herdr tab engine of s1 unknown: read Herdr foreground processes: read unix: i/o timeout",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			warnings := &bytes.Buffer{}
			dir := t.TempDir()
			proof := tc.proof
			engineErr := tc.engineErr
			reader := tabViewReader{
				runtime:   &config.Runtime{Paths: values},
				warn:      warnings,
				lifecycle: tabIndicatorWarnings{dir: dir, info: true},
				prove: func(_ context.Context, seat fleetdb.Seat, _ paths.Values) (fleetdb.Seat, bool, error) {
					return seat, tc.owned, proof
				},
				engine: func(context.Context, fleetdb.Seat) (bool, error) { return tc.engine, engineErr },
			}
			got, err := reader.views(ctx, target, "endpoint", []herdr.TabPane{pane})
			if err != nil || len(got) != tc.views {
				t.Fatalf("views=%+v err=%v warnings=%q", got, err, warnings)
			}
			if tc.proof != nil {
				path := filepath.Join(dir, "tab-status"+herdr.ErrorLogSuffix)
				logged, readErr := os.ReadFile(path)
				_, row, _ := strings.Cut(string(logged), "\t")
				if tc.lifecycle == "" && (!strings.Contains(warnings.String(), tc.proof.Error()) || len(logged) != 0) {
					t.Fatalf("unproved owner diagnostic=%q, %s=%q", warnings, path, logged)
				}
				if tc.lifecycle != "" && (warnings.Len() != 0 || readErr != nil || row != "INFO\t"+tc.lifecycle+"\n") {
					t.Fatalf("lifecycle diagnostic: warnings=%q %s row=%q (%v), want %q",
						warnings, path, row, readErr, "INFO\t"+tc.lifecycle+"\n")
				}
				return
			}
			if got[0].State != tc.state || got[0].Identity != "seat1:s1" ||
				(tc.engineErr == nil && warnings.Len() != 0) {
				t.Fatalf("decoration=%+v warnings=%q", got[0], warnings)
			}
			if tc.lifecycle != "" {
				path := filepath.Join(dir, "tab-status"+herdr.ErrorLogSuffix)
				logged, readErr := os.ReadFile(path)
				if _, row, _ := strings.Cut(string(logged), "\t"); warnings.Len() != 0 || readErr != nil ||
					row != "INFO\t"+tc.lifecycle+"\n" {
					t.Fatalf("lifecycle diagnostic: warnings=%q %s row=%q (%v), want %q",
						warnings, path, row, readErr, "INFO\t"+tc.lifecycle+"\n")
				}
				return
			}
			if tc.engineErr != nil {
				if !strings.Contains(warnings.String(), tc.engineErr.Error()) {
					t.Fatalf("missing foreground diagnostic: %s", warnings)
				}
				provider := herdrTabProvider{
					scan: func(context.Context) (FleetScan, error) {
						return FleetScan{
							Rows: []compose.Row{
								{
									Backend: "herdr",
									SeatID:  "seat1",
									ID:      "s1",
									Socket:  "endpoint",
									PaneID:  "w1:p1",
									Kind:    compose.LiveClaude,
								},
							},
						}, nil
					},
					views: func(ctx context.Context, c headless.Chat, socket string) ([]herdr.TabDecoration, error) {
						return reader.views(ctx, c, socket, []herdr.TabPane{pane})
					},
					inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
						return headless.Status{State: "idle"}, nil
					},
					mode: func() (string, error) { return "emoji", nil }, warn: warnings,
				}
				if tabs, err := provider.tabs(
					ctx,
					"endpoint",
					true,
				); err != nil || len(tabs) != 1 ||
					tabs[0].State != "unknown" {
					t.Fatalf("unavailable evidence became known state: tabs=%+v err=%v", tabs, err)
				}
			}
			if valid, err := got[0].Validate(ctx); err != nil || !valid {
				t.Fatalf("proved owner valid=%t err=%v", valid, err)
			}
			if tc.engineErr != nil {
				engineErr = nil
				if valid, err := got[0].Validate(ctx); err != nil || valid {
					t.Fatalf("changed foreground evidence must invalidate unknown: valid=%t err=%v", valid, err)
				}
				engineErr = tc.engineErr
			}
			proof = errors.New("seat seat1 supervisor birth changed during proof")
			if valid, err := got[0].Validate(ctx); err != nil || valid ||
				!strings.Contains(warnings.String(), "supervisor birth changed") {
				t.Fatalf("unproved at validation valid=%t err=%v warnings=%q", valid, err, warnings)
			}
		})
	}
}

// No agent_session on native panes: the proved seat's terminal (or a replaced chat's) must be the pane's,
// at discovery and again at final validation.
func TestHerdrTabNativePaneWithoutAgentSession(t *testing.T) {
	other := `{"source":"herdr:claude","agent":"claude","kind":"id","value":"s2"}`
	for _, tc := range []struct {
		name, seatTerminal string
		session            string
		claimedTerminal    string
		// replaced: the claimed seat moved to a new tab, its row retired; the replacement judges the claim.
		replaced bool
		views    int
		warning  string
	}{
		{name: "the seat's terminal proves the pane", seatTerminal: "term1", views: 1},
		{name: "a seat with no recorded terminal", seatTerminal: "", views: 0},
		{name: "another terminal", seatTerminal: "term2", views: 0},
		{name: "an agent_session naming another chat", seatTerminal: "term1", views: 0, session: other},
		{
			name: "an agent_session naming a chat execed into the same terminal", seatTerminal: "term1", views: 0,
			session: other, claimedTerminal: "term1",
		},
		{
			name: "a stale agent_session naming a chat born in another terminal", seatTerminal: "term1", views: 1,
			session: other, claimedTerminal: "term0",
		},
		{
			name: "a stale agent_session naming a chat replaced into another terminal", seatTerminal: "term1", views: 1,
			session: other, claimedTerminal: "term2", replaced: true,
		},
		{
			name: "an agent_session naming this chat born in another terminal", seatTerminal: "term0", views: 0,
			session: `{"source":"herdr:claude","agent":"claude","kind":"id","value":"s1"}`,
		},
		{
			name: "an agent_session of an unknown kind, the seat's terminal proves the pane", seatTerminal: "term1",
			views: 1, session: `{"source":"herdr:claude","agent":"claude","kind":"future","value":"s1"}`,
			warning: "Herdr tab w1:t1 of s1: unusable tab agent_session: unsupported kind \"future\"; the pane's terminal proves it\n",
		},
		{
			name: "an agent_session with no value, the seat's terminal proves the pane", seatTerminal: "term1",
			views: 1, session: `{"kind":"id"}`,
			warning: "Herdr tab w1:t1 of s1: unusable tab agent_session: incomplete: {\"kind\":\"id\"}; the pane's terminal proves it\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testjail.Fleet(t)
			values := got(paths.Resolve())(t)
			ctx := context.Background()
			putSeat := func(terminal string) {
				t.Helper()
				db := fleetdb.OpenSharedState(ctx, values)
				if err := db.PutSeat(ctx, fleetdb.Seat{
					SeatID: "seat1", SessionID: "s1", Engine: "cc", Backend: "herdr", HerdrSocket: "endpoint",
					HerdrPane: "w1:p1", HerdrWorkspace: "w1", HerdrTerminalID: terminal, State: "live",
				}); err != nil {
					t.Fatal(err)
				}
				must(t, db.Close())
			}
			putSeat(tc.seatTerminal)
			if tc.claimedTerminal != "" {
				db := fleetdb.OpenSharedState(ctx, values)
				claimed := fleetdb.Seat{
					SeatID: "seat2", SessionID: "s2", Engine: "cc", Backend: "herdr", HerdrSocket: "endpoint",
					HerdrPane: "w1:p1", HerdrWorkspace: "w1", HerdrTerminalID: tc.claimedTerminal, State: "lost",
				}
				if tc.replaced {
					claimed.SeatID, claimed.HerdrPane, claimed.HerdrWorkspace, claimed.State = "seat3", "w2:p1", "w2", "live"
				}
				must(t, db.PutSeat(ctx, claimed))
				must(t, db.Close())
			}
			pane := herdr.TabPane{Pane: "w1:p1", Terminal: "term1", Tab: "w1:t1", Workspace: "w1"}
			if tc.session != "" {
				pane.Session = []byte(tc.session)
			}
			target := headless.Chat{
				ID:      "s1",
				SeatID:  "seat1",
				Backend: "herdr",
				Socket:  "endpoint",
				Pane:    "w1:p1",
				Live:    true,
			}
			warnings := &bytes.Buffer{}
			reader := tabViewReader{
				runtime: &config.Runtime{Paths: values},
				warn:    warnings,
				prove: func(_ context.Context, seat fleetdb.Seat, _ paths.Values) (fleetdb.Seat, bool, error) {
					return seat, true, nil
				},
				engine: func(context.Context, fleetdb.Seat) (bool, error) { return true, nil },
			}
			got, err := reader.views(ctx, target, "endpoint", []herdr.TabPane{pane})
			if err != nil || len(got) != tc.views || warnings.String() != tc.warning {
				t.Fatalf("views=%+v err=%v warnings=%q, want warnings %q", got, err, warnings, tc.warning)
			}
			if tc.views == 0 {
				return
			}
			if got[0].Identity != "seat1:s1" || got[0].Terminal != "term1" {
				t.Fatalf("decoration=%+v", got[0])
			}
			if valid, err := got[0].Validate(ctx); err != nil || !valid {
				t.Fatalf("proved native pane valid=%t err=%v", valid, err)
			}
			putSeat("term9")
			if valid, err := got[0].Validate(ctx); err != nil || valid {
				t.Fatalf("a seat moved to another terminal must invalidate: valid=%t err=%v", valid, err)
			}
		})
	}
}

// `herdr pane move` renames a chat's pane and keeps its terminal. The painter's read-only scan names the
// new pane first; its tab must still be viewed, as the view's proof is what records the new pane.
func TestHerdrTabNativePaneMovedToAnotherWorkspace(t *testing.T) {
	for _, tc := range []struct {
		name, seatTerminal string
		session            string
		views              int
	}{
		{name: "the same terminal", seatTerminal: "term1", views: 1},
		{name: "another terminal", seatTerminal: "term2"},
		{
			name:    "no recorded terminal",
			session: `{"source":"herdr:claude","agent":"claude","kind":"id","value":"s1"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testjail.Fleet(t)
			values := got(paths.Resolve())(t)
			ctx := context.Background()
			store := func(ctx context.Context, seat fleetdb.Seat) error {
				db := fleetdb.OpenSharedState(ctx, values)
				return errors.Join(db.PutSeat(ctx, seat), db.Close())
			}
			must(t, store(ctx, fleetdb.Seat{
				SeatID: "seat1", SessionID: "s1", Engine: "cc", Backend: "herdr", HerdrSocket: "endpoint",
				HerdrPane: "w1:p1", HerdrWorkspace: "w1", HerdrTerminalID: tc.seatTerminal, State: "live",
			}))
			pane := herdr.TabPane{Pane: "w2:p1", Terminal: "term1", Tab: "w2:t1", Workspace: "w2"}
			if tc.session != "" {
				pane.Session = []byte(tc.session)
			}
			reader := tabViewReader{
				runtime: &config.Runtime{Paths: values},
				warn:    &bytes.Buffer{},
				prove: func(ctx context.Context, seat fleetdb.Seat, _ paths.Values) (fleetdb.Seat, bool, error) {
					seat.HerdrPane, seat.HerdrWorkspace = pane.Pane, pane.Workspace
					return seat, true, store(ctx, seat)
				},
				engine: func(context.Context, fleetdb.Seat) (bool, error) { return true, nil },
			}
			target := headless.Chat{
				ID: "s1", SeatID: "seat1", Backend: "herdr", Socket: "endpoint", Pane: "w2:p1", Live: true,
			}
			got, err := reader.views(ctx, target, "endpoint", []herdr.TabPane{pane})
			if err != nil || len(got) != tc.views {
				t.Fatalf("views=%+v err=%v, want %d", got, err, tc.views)
			}
			if tc.views == 0 {
				return
			}
			if valid, err := got[0].Validate(ctx); err != nil || !valid {
				t.Fatalf("moved pane valid=%t err=%v", valid, err)
			}
			if seat, found, err := reader.seat(ctx, "s1", "seat1"); err != nil || !found || seat.HerdrPane != "w2:p1" {
				t.Fatalf("recorded seat=%+v found=%t err=%v, want pane w2:p1", seat, found, err)
			}
		})
	}
}

// A live bridge tab is acted on only while the proof names the view's own tmux client and session.
func TestHerdrTabBridgeProofGatesLiveViews(t *testing.T) {
	focused := false
	panes := []herdr.TabPane{{
		Pane: "w1:p1", Terminal: "term1", Tab: "w1:t1", Workspace: "w1", Focused: &focused,
		Session: []byte(`{"source":"pfm","agent":"claude","kind":"id","value":"s1"}`),
	}}
	for _, tc := range []struct {
		name    string
		proof   call.HerdrBridge
		err     error
		valid   bool
		wantErr string
	}{
		{name: "proved", proof: call.HerdrBridge{TmuxSocket: "/fixture/tmux/cc-1", Session: "cc-1", ClientPID: 10}, valid: true},
		{name: "unproved", err: errors.New("herdr pane w1:p1 bridge ownership unproved: not attached"), wantErr: "not attached"},
		{name: "other-client", proof: call.HerdrBridge{TmuxSocket: "/fixture/tmux/cc-1", Session: "cc-1", ClientPID: 99}},
		{name: "other-chat", proof: call.HerdrBridge{TmuxSocket: "/fixture/tmux/cc-2", Session: "cc-2", ClientPID: 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := tabViewReader{
				runtime: &config.Runtime{Paths: paths.Values{TmuxDir: "/fixture/tmux"}},
				tmux: func(_ context.Context, socket string, args ...string) (string, error) {
					if socket != "/fixture/tmux/cc-1" {
						return "", fmt.Errorf("tmux -S %s %s: exit status 1", socket, args[0])
					}
					if args[0] == "list-clients" {
						return "10\n", nil
					}
					return `{"session_id":"s1","seq":1}`, nil
				},
				resolve: func(context.Context, int) (herdr.Location, bool, error) {
					return herdr.Location{Socket: "endpoint", Pane: "w1:p1", Terminal: "term1"}, true, nil
				},
				bridge: func(_ context.Context, socket, pane string) (call.HerdrBridge, error) {
					if socket != "endpoint" || pane != "w1:p1" {
						t.Errorf("bridge proof of %s %s", socket, pane)
					}
					return tc.proof, tc.err
				},
			}
			// headless.Chat carries the tmux socket NAME, resolved by the reader under the runtime's TmuxDir.
			target := headless.Chat{ID: "s1", Live: true, Socket: "cc-1", Session: "cc-1"}
			got, err := reader.views(context.Background(), target, "endpoint", panes)
			if err != nil || len(got) != 1 {
				t.Fatalf("views=%+v err=%v", got, err)
			}
			valid, err := got[0].Validate(context.Background())
			if valid != tc.valid || (tc.wantErr == "") != (err == nil) ||
				err != nil && !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("bridge validation = %t, %v; want %t naming %q", valid, err, tc.valid, tc.wantErr)
			}
		})
	}
}

// One chat's view failure is named and skipped; a socket-wide pane listing failure fails the tick.
func TestHerdrTabProviderOneChatFailureKeepsOthers(t *testing.T) {
	warnings := &bytes.Buffer{}
	listErr := error(nil)
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			return FleetScan{Rows: []compose.Row{
				{ID: "s1", Name: "Broken", Kind: compose.LiveClaude},
				{ID: "s2", Name: "Bridge", Kind: compose.LiveClaude},
			}}, nil
		},
		inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
			return headless.Status{State: "blocked"}, nil
		},
		views: func(_ context.Context, target headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			if listErr != nil {
				return nil, listErr
			}
			if target.ID == "s1" {
				return nil, errors.New("list tab tmux clients: server gone")
			}
			return []herdr.TabDecoration{{Pane: "w1:p2", Identity: "s2"}}, nil
		},
		mode: func() (string, error) { return "emoji", nil }, warn: warnings,
	}
	got, err := provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 1 || got[0].Identity != "s2" ||
		warnings.String() != "Herdr tab status of s1: list tab tmux clients: server gone\n" {
		t.Fatalf("tabs=%+v err=%v warnings=%s", got, err, warnings)
	}
	// A repeated failure is named once while it lasts, and afresh after a readable tick.
	persisted := warnings.String()
	provider.warn = &tickWarnings{out: warnings}
	broken := true
	views := provider.views
	provider.views = func(ctx context.Context, target headless.Chat, socket string) ([]herdr.TabDecoration, error) {
		if target.ID == "s1" && !broken {
			return nil, nil
		}
		return views(ctx, target, socket)
	}
	for _, failing := range []bool{true, true, true, false, true} {
		broken = failing
		must(t, last2(provider.tabs(context.Background(), "endpoint", true)))
	}
	if named := strings.Count(strings.TrimPrefix(warnings.String(), persisted), "server gone"); named != 2 {
		t.Fatalf("a recurring chat failure was named %d times over 5 ticks, want 2: %s", named, warnings)
	}
	listErr = fmt.Errorf("%w: socket refused", errTabPaneList)
	_, err = provider.tabs(context.Background(), "endpoint", true)
	if err == nil || err.Error() != "locate tab views of s1: list Herdr tab panes: socket refused" {
		t.Fatalf("pane listing failure=%v", err)
	}
}

// Tabs carry the theme's glyphs; an unreadable theme is named and painting goes on with defaults.
func TestHerdrTabProviderCarriesTheThemeGlyphs(t *testing.T) {
	themeGlyphs := herdr.TabGlyphs{Blocked: herdr.TabFrames{"🟣", "🔘"}}
	var readErr error
	warn := &bytes.Buffer{}
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			return FleetScan{
				Rows: []compose.Row{{ID: "s1", Socket: "tmux", Name: "Chat", Kind: compose.LiveClaude}},
			}, nil
		},
		inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
			return headless.Status{State: "blocked"}, nil
		},
		views: func(context.Context, headless.Chat, string) ([]herdr.TabDecoration, error) {
			return []herdr.TabDecoration{{Pane: "w1:p2", Identity: "tmux"}, {Pane: "w1:p3", Identity: "tmux"}}, nil
		},
		mode:   func() (string, error) { return "emoji", nil },
		glyphs: func() (herdr.TabGlyphs, error) { return themeGlyphs, readErr },
		warn:   warn,
	}
	got, err := provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 2 {
		t.Fatalf("tabs=%+v err=%v", got, err)
	}
	for _, d := range got {
		if !reflect.DeepEqual(d.Glyphs, themeGlyphs) {
			t.Fatalf("decoration glyphs=%+v, want the theme's %+v", d.Glyphs, themeGlyphs)
		}
	}
	readErr = errors.New("parse state.json: unexpected end")
	got, err = provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0].Glyphs, herdr.TabGlyphs{}) {
		t.Fatalf("an unreadable theme: tabs=%+v err=%v, want the tabs with the default glyphs", got, err)
	}
	has(t, warn.String(), "Herdr tab glyphs of the theme: parse state.json", "an unreadable theme was not named")
	// An unreadable configuration paints the default mode, named.
	readErr = nil
	warn.Reset()
	provider.mode = func() (string, error) {
		return "", errors.New("load Herdr tab status configuration: parse config.json: unexpected end")
	}
	got, err = provider.tabs(context.Background(), "endpoint", true)
	if err != nil || len(got) != 2 || !reflect.DeepEqual(got[0].Glyphs, themeGlyphs) {
		t.Fatalf("an unreadable configuration: tabs=%+v err=%v, want the tabs in the default emoji mode", got, err)
	}
	if want := "Herdr tab status configuration: load Herdr tab status configuration: parse config.json: unexpected end" +
		" (painting the default emoji mode)\n"; warn.String() != want {
		t.Fatalf("an unreadable configuration was named %q, want %q", warn.String(), want)
	}
}

// Off and text modes draw no theme glyph, so they never read the theme nor name its failure.
func TestHerdrTabProviderReadsNoGlyphsOutsideEmojiMode(t *testing.T) {
	for _, mode := range []string{herdr.TabStatusOff, "text"} {
		warn := &bytes.Buffer{}
		read := false
		provider := herdrTabProvider{
			scan: func(context.Context) (FleetScan, error) { return FleetScan{}, nil },
			mode: func() (string, error) { return mode, nil },
			glyphs: func() (herdr.TabGlyphs, error) {
				read = true
				return herdr.TabGlyphs{}, errors.New("parse state.json: unexpected end")
			},
			warn: warn,
		}
		if _, err := provider.tabs(context.Background(), "endpoint", true); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if read || warn.Len() > 0 {
			t.Fatalf("%s: glyphs read=%v warn=%q, want neither", mode, read, warn.String())
		}
	}
}

// Only a fresh listing proving the pane gone drops its stale decoration without a diagnostic.
func TestHerdrTabProviderPaneClosesDuringStatus(t *testing.T) {
	for _, tc := range []struct {
		name, result, code string
		quiet              bool
	}{
		{"closed", `{"type":"pane_list","panes":[]}`, "agent_not_found", true},
		{"still present", `{"type":"pane_list","panes":[{"pane_id":"w1:p1","terminal_id":"term","workspace_id":"w1","tab_id":"tab","focused":false}]}`, "agent_not_found", false},
		{"moved terminal", `{"type":"pane_list","panes":[{"pane_id":"w2:p2","terminal_id":"term","workspace_id":"w2","tab_id":"new-tab","focused":false}]}`, "agent_not_found", false},
		{"broken enumeration", `{"type":"broken"}`, "agent_not_found", false},
		{"other refusal", `{"type":"pane_list","panes":[]}`, "permission_denied", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			socket := nativeChatSocket(
				t,
				func(nativeChatRequest) (any, string) { return json.RawMessage(tc.result), "" },
			)
			var warnings bytes.Buffer
			provider := herdrTabProvider{
				scan: func(context.Context) (FleetScan, error) {
					return FleetScan{
						Rows: []compose.Row{
							{Backend: "herdr", ID: "s1", Socket: socket, PaneID: "w1:p1", Kind: compose.LiveClaude},
						},
					}, nil
				},
				views: func(context.Context, headless.Chat, string) ([]herdr.TabDecoration, error) {
					return []herdr.TabDecoration{{Pane: "w1:p1", Terminal: "term", Identity: "s1"}}, nil
				},
				inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
					return headless.Status{}, fmt.Errorf(
						"read endpoint: %w",
						&herdr.Refusal{Request: "agent.get pfm-seat", Code: tc.code, Message: "target missing"},
					)
				},
				mode: func() (string, error) { return "emoji", nil }, warn: &warnings,
			}
			views := got(provider.tabs(context.Background(), socket, true))(t)
			if tc.quiet {
				if len(views) != 0 || warnings.Len() != 0 {
					t.Fatalf("closed tab painted/logged: views=%v warning=%s", views, &warnings)
				}
			} else if warnings.Len() == 0 {
				t.Fatal("unproved disappearance concealed a real fault")
			}
		})
	}
}

// A tick that could not finish keeps each missing agent's grace running.
func TestHerdrTabProviderFailedTickKeepsMissingAgents(t *testing.T) {
	since := time.Unix(100, 0)
	provider := herdrTabProvider{
		scan:          func(context.Context) (FleetScan, error) { return FleetScan{}, errors.New("scan failed") },
		mode:          func() (string, error) { return "text", nil },
		warn:          &bytes.Buffer{},
		missingAgents: map[string]time.Time{"seat": since},
	}
	if _, err := provider.tabs(context.Background(), "endpoint", true); err == nil {
		t.Fatal("a failed scan reported no error")
	}
	if want := map[string]time.Time{"seat": since}; !maps.Equal(provider.missingAgents, want) {
		t.Fatalf("missing agents after a failed tick = %v, want %v", provider.missingAgents, want)
	}
}
