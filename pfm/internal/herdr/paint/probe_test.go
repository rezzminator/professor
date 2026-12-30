package paint

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
)

// The probe is quiet until an input no hook announces changes (transcript, engine, setting, revision);
// a chat's or pane's own change reuses the scan; moved terminal, unknown or retitled past the scan re-scans.
// A tabless chat's turn is none; the engine is re-read after tabEngineProbe; an unreadable pane list errors.
func TestHerdrTabProbeSeesWhatNoHookAnnounces(t *testing.T) {
	dir := t.TempDir()
	transcript, untabbed := filepath.Join(dir, "s1.jsonl"), filepath.Join(dir, "s2.jsonl")
	other := filepath.Join(dir, "s3.jsonl")
	for _, path := range []string{transcript, untabbed, other} {
		must(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	}
	appendLine := func(path, line string) {
		t.Helper()
		file := got(os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600))(t)
		_, writeErr := file.WriteString(line + "\n")
		if closeErr := file.Close(); writeErr != nil || closeErr != nil {
			t.Fatalf("append %s to %s: %v %v", line, path, writeErr, closeErr)
		}
	}
	focused := true
	mode, alive, revision, terminal := "emoji", true, uint64(1), "term1"
	bridgedRevision, unproved := uint64(1), false
	var panesErr, modeErr error
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	probe := &tabProbe{
		panes: func(context.Context, string) ([]herdr.TabPane, error) {
			return []herdr.TabPane{{
				Pane: "w1:p1", Terminal: terminal, Workspace: "w1", Tab: "w1:t1",
				Focused: &focused, Revision: revision, State: "idle",
			}, {
				Pane: "w1:p2", Terminal: "term2", Workspace: "w1", Tab: "w1:t2",
				Focused: &focused, Revision: bridgedRevision, State: "idle",
			}}, panesErr
		},
		foreground: func(_ context.Context, seat fleetdb.Seat) (bool, error) {
			if seat.HerdrSocket != "endpoint" || seat.HerdrPane != "w1:p1" && seat.HerdrPane != "w1:p2" {
				t.Errorf("foreground probed seat %+v, want a tabbed chat's pane on the endpoint", seat)
			}
			return alive || seat.HerdrPane == "w1:p2", nil
		},
		clock: clk,
	}
	scans, name, landing := 0, "Chat", ""
	var inspected, viewed []string
	warnings := &tickWarnings{out: &bytes.Buffer{}}
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			scans++
			var size int64
			if landing != "" { // the index read the transcript, then the title landed
				info := got(os.Stat(transcript))(t)
				size = info.Size()
				appendLine(transcript, landing)
				landing = ""
			}
			return FleetScan{Rows: []compose.Row{{
				Backend: "herdr", SeatID: "seat1", ID: "s1", Socket: "endpoint", PaneID: "w1:p1",
				Path: transcript, Name: name, Kind: compose.LiveClaude, Size: size,
			}, {
				Backend: "tmux", SeatID: "seat2", ID: "s2", Path: untabbed, Name: "Elsewhere", Kind: compose.LiveClaude,
			}, {
				Backend: "tmux", SeatID: "seat3", ID: "s3", Socket: "endpoint", PaneID: "%3",
				Path: other, Name: "Other", Kind: compose.LiveClaude,
			}}}, nil
		},
		inspect: func(_ context.Context, c headless.Chat, _ time.Time) (headless.Status, error) {
			inspected = append(inspected, c.ID)
			return headless.Status{State: "idle"}, nil
		},
		views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			viewed = append(viewed, c.ID)
			switch c.ID {
			case "s2":
				if unproved {
					_, _ = warnings.Write([]byte("Herdr tab of s2 left untouched: seat seat2 ownership unproved\n"))
				}
				return nil, nil
			case "s3": // a tmux chat's tab shows on the Herdr pane its client runs in
				return []herdr.TabDecoration{{Pane: "w1:p2", Identity: c.SeatID + ":" + c.ID}}, nil
			}
			return []herdr.TabDecoration{{Pane: c.Pane, Identity: c.SeatID + ":" + c.ID}}, nil
		},
		mode:  func() (string, error) { return mode, modeErr },
		warn:  warnings,
		probe: probe,
	}
	ctx := context.Background()
	assertChanged := func(step string, want bool) {
		t.Helper()
		got, err := provider.changed(ctx, "endpoint")
		if err != nil || got != want {
			t.Fatalf("%s: changed = %t, %v; want %t", step, got, err, want)
		}
	}
	enumerate := func() {
		t.Helper()
		must(t, last2(provider.tabs(ctx, "endpoint", true)))
	}
	// reread reads not fresh, as a probed change does, and checks the scans and inspections it took.
	reread := func(step string, wantScans int, wantInspected ...string) []herdr.TabDecoration {
		t.Helper()
		scans, inspected = 0, nil
		decorations, err := provider.tabs(ctx, "endpoint", false)
		if err != nil || scans != wantScans || !slices.Equal(inspected, wantInspected) || len(decorations) != 2 {
			t.Fatalf("%s: scans %d, inspected %q, %d tabs, %v; want %d scans, inspected %q, 2 tabs",
				step, scans, inspected, len(decorations), err, wantScans, wantInspected)
		}
		return decorations
	}
	assertChanged("before any enumeration", true)
	enumerate()
	assertChanged("right after an enumeration", false)
	assertChanged("probed again with nothing new", false)

	appendTurn := func(path string) { t.Helper(); appendLine(path, `{"type":"assistant","isApiErrorMessage":true}`) }
	appendTurn(untabbed)
	assertChanged("a turn of a chat with no tab", false)
	appendTurn(transcript)
	assertChanged("a turn only the tabbed chat's transcript holds", true)
	reread("the transcript's turn re-read", 0, "s1")
	assertChanged("the transcript's turn enumerated", false)

	for _, title := range []struct{ step, line, name string }{
		{"an AI title", `{"type":"ai-title","aiTitle":"Fixing the tabs","sessionId":"s1"}`, "Fixing the tabs"},
		{"a /rename", `{"type":"custom-title","customTitle":"Tab work","sessionId":"s1"}`, "Tab work"},
	} {
		appendLine(transcript, title.line)
		assertChanged(title.step+" the transcript gained", true)
		name = title.name // the index reads it on the next scan
		if got := reread(title.step+" re-read", 1, "s1", "s3"); got[0].Name != title.name {
			t.Fatalf("%s: the tab of s1 is named %q, want %q", title.step, got[0].Name, title.name)
		}
		assertChanged(title.step+" enumerated", false)
	}
	appendLine(transcript, `{"type":"custom-title","customTitle":"Tab work","sessionId":"s1"}`)
	assertChanged("a restated title the transcript gained", true)
	reread("the restated title re-read", 0, "s1") // Claude restates its titles every few turns: no rename
	assertChanged("the restated title enumerated", false)
	landing = `{"type":"ai-title","aiTitle":"Landed mid-scan","sessionId":"s1"}`
	enumerate()
	assertChanged("a title landing while the scan ran", true)
	name = "Landed mid-scan"
	if got := reread("the title landed mid-scan re-read", 1, "s1", "s3"); got[0].Name != name {
		t.Fatalf("a title landing mid-scan: the tab of s1 is named %q, want %q", got[0].Name, name)
	}
	assertChanged("the title landed mid-scan enumerated", false)

	alive = false
	clk.Advance(tabEngineProbe - time.Nanosecond)
	assertChanged("the engine left its pane's foreground within tabEngineProbe of its last read", false)
	clk.Advance(time.Nanosecond)
	assertChanged("the engine left its pane's foreground", true)
	reread("the dead engine re-read", 0, "s1")
	assertChanged("the dead engine enumerated", false)

	mode = herdr.TabStatusOff
	assertChanged("the tab status setting turned off", true)
	enumerate()

	revision++
	assertChanged("the pane's Herdr revision moved", true)
	reread("the new revision re-read", 0, "s1")
	assertChanged("the new revision enumerated", false)

	terminal = "term9"
	assertChanged("the pane's terminal moved", true)
	reread("the moved terminal re-read", 1, "s1", "s3")
	assertChanged("the moved terminal enumerated", false)

	bridgedRevision++
	assertChanged("the pane a tmux chat's tab shows on moved", true)
	reread("the tmux chat's pane re-read", 0, "s3")
	assertChanged("the tmux chat's pane enumerated", false)

	modeErr = errors.New("config unreadable")
	if got, err := provider.changed(ctx, "endpoint"); !got || err == nil {
		t.Fatalf("unreadable setting: changed = %t, %v; want a change and the named failure", got, err)
	}
	modeErr = nil
	reread("the read after a probe that could not tell", 1, "s1", "s3")

	unproved = true
	enumerate()
	unproved = false
	appendTurn(transcript)
	assertChanged("a turn after a read that left a chat's owner unproved", true)
	viewed = nil
	reread("the turn re-read", 0, "s1")
	if want := []string{"s1", "s2"}; !slices.Equal(viewed, want) {
		t.Fatalf("views read %q, want %q: a chat whose views named a failure is read again", viewed, want)
	}

	panesErr = errors.New("pane.list refused")
	if got, err := provider.changed(ctx, "endpoint"); !got || err == nil ||
		!strings.Contains(err.Error(), "pane.list refused") {
		t.Fatalf("unreadable panes: changed = %t, %v; want a change and the named failure", got, err)
	}
	panesErr = nil
	provider.scan = func(context.Context) (FleetScan, error) { return FleetScan{}, errors.New("fleet denied") }
	if _, err := provider.tabs(ctx, "endpoint", true); err == nil {
		t.Fatal("a failed scan enumerated")
	}
	assertChanged("after a failed enumeration", true)
}

// OpenCode's title lives only in its store: a retitle (mid-scan or newly tabbed too) is a change;
// an untabbed chat's turn is none, so the whole store is not re-read.
func TestHerdrTabProbeSeesATabbedOpenCodeChatRetitled(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	store := got(sqlitedb.OpenStore(ctx, index.OpenCodeStorePath(root)))(t)
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	must(t, last2(store.Exec(
		`CREATE TABLE session(id TEXT,parent_id TEXT,title TEXT,directory TEXT,time_created INT,time_updated INT);`+
			`INSERT INTO session VALUES('ses_tab',NULL,'New session','/work',1,1),('ses_other',NULL,'other','/work',1,1);`,
	)))
	focused := true
	var duringScan func()
	probe := &tabProbe{
		panes: func(context.Context, string) ([]herdr.TabPane, error) {
			return []herdr.TabPane{{
				Pane: "w1:p1", Terminal: "term1", Workspace: "w1", Tab: "w1:t1",
				Focused: &focused, Revision: 1, State: "idle",
			}}, nil
		},
		foreground:    func(context.Context, fleetdb.Seat) (bool, error) { return true, nil },
		openCodeRoots: []string{root},
	}
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			if duringScan != nil {
				duringScan()
				duringScan = nil
			}
			return FleetScan{Rows: []compose.Row{{
				Backend: "herdr", SeatID: "seat1", ID: "ses_tab", Socket: "endpoint", PaneID: "w1:p1",
				Name: "New session", Kind: compose.LiveOpenCode,
			}}}, nil
		},
		inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
			return headless.Status{State: "idle"}, nil
		},
		views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			return []herdr.TabDecoration{{Pane: c.Pane, Identity: c.SeatID + ":" + c.ID}}, nil
		},
		mode:  func() (string, error) { return "emoji", nil },
		warn:  &bytes.Buffer{},
		probe: probe,
	}
	assertChanged := func(step string, want bool) {
		t.Helper()
		got, err := provider.changed(ctx, "endpoint")
		if err != nil || got != want {
			t.Fatalf("%s: changed = %t, %v; want %t", step, got, err, want)
		}
	}
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("a newly tabbed OpenCode chat, its title not read before the scan", true)
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("after the enumeration", false)
	must(t, last2(store.Exec(
		`UPDATE session SET title='other retitled',time_updated=2 WHERE id='ses_other'`,
	)))
	assertChanged("an untabbed OpenCode chat retitled", false)
	must(t, last2(store.Exec(`UPDATE session SET title='Fix the parser',time_updated=3 WHERE id='ses_tab'`)))
	assertChanged("the tabbed OpenCode chat retitled", true)
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("after re-enumerating", false)
	duringScan = func() {
		must(t, last2(store.Exec(
			`UPDATE session SET title='Fix the lexer',time_updated=4 WHERE id='ses_tab'`,
		)))
	}
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("the tabbed OpenCode chat retitled during the scan", true)
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("after the enumeration that painted it", false)
}

// omp rewrites a title in place at the head of its session file: a tabbed chat's new title is a change though the
// file kept its size and time, and one the enumeration took is none.
func TestHerdrTabProbeSeesATabbedOMPChatRetitled(t *testing.T) {
	path := filepath.Join(t.TempDir(), "2030-01-02T03-04-05-006Z_s1.jsonl")
	stamp := time.Unix(1_700_000_000, 0)
	retitle := func(title string) {
		t.Helper()
		must(t, os.WriteFile(path, []byte(`{"type":"title","v":1,"title":"`+title+`"}`+"\n"+
			`{"type":"session","id":"s1","cwd":"/fixture"}`+"\n"), 0o600))
		must(t, os.Chtimes(path, stamp, stamp))
	}
	retitle("First")
	focused := true
	provider := herdrTabProvider{
		scan: func(context.Context) (FleetScan, error) {
			return FleetScan{Rows: []compose.Row{{
				Backend: "herdr", SeatID: "seat1", ID: "s1", Socket: "endpoint", PaneID: "w1:p1",
				Path: path, Name: "First", Kind: compose.LiveOMP,
			}}}, nil
		},
		inspect: func(context.Context, headless.Chat, time.Time) (headless.Status, error) {
			return headless.Status{State: "idle"}, nil
		},
		views: func(_ context.Context, c headless.Chat, _ string) ([]herdr.TabDecoration, error) {
			return []herdr.TabDecoration{{Pane: c.Pane, Identity: c.SeatID + ":" + c.ID}}, nil
		},
		mode: func() (string, error) { return "emoji", nil },
		warn: &bytes.Buffer{},
		probe: &tabProbe{
			panes: func(context.Context, string) ([]herdr.TabPane, error) {
				return []herdr.TabPane{{
					Pane: "w1:p1", Terminal: "term1", Workspace: "w1", Tab: "w1:t1",
					Focused: &focused, Revision: 1, State: "idle",
				}}, nil
			},
			foreground: func(context.Context, fleetdb.Seat) (bool, error) { return true, nil },
		},
	}
	ctx := context.Background()
	assertChanged := func(step string, want bool) {
		t.Helper()
		got, err := provider.changed(ctx, "endpoint")
		if err != nil || got != want {
			t.Fatalf("%s: changed = %t, %v; want %t", step, got, err, want)
		}
	}
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("after the enumeration", false)
	retitle("First")
	assertChanged("the same title written again", false)
	retitle("Other")
	assertChanged("the title rewritten in place", true)
	must(t, last2(provider.tabs(ctx, "endpoint", true)))
	assertChanged("after the enumeration that painted it", false)
}
