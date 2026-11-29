package herdr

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
	"slices"
	"strings"
	"testing"
	"time"
)

// phaseOff is a time 100 ms into an odd half-second: the blink's off-phase.
var phaseOff = time.UnixMilli(1_000_000_600)

func TestEveryStatusMapsToItsOwnIndicatorInBothPhases(t *testing.T) {
	cases := []struct {
		status string
		on     map[string]string
		off    map[string]string
	}{
		{"idle", nil, nil},
		{
			"working",
			map[string]string{IndicatorWorking: GlyphWorking},
			map[string]string{IndicatorWorking: GlyphWorking},
		},
		{"blocked", map[string]string{IndicatorBlocked: GlyphBlocked}, nil},
		{"done", map[string]string{IndicatorDone: GlyphDone}, map[string]string{IndicatorDone: GlyphDone}},
		{
			"unknown",
			map[string]string{IndicatorUnknown: GlyphUnknown},
			map[string]string{IndicatorUnknown: GlyphUnknown},
		},
	}
	for _, tc := range cases {
		for _, phase := range []struct {
			name string
			at   time.Time
			want map[string]string
		}{{"on", phaseOn, tc.on}, {"off", phaseOff, tc.off}} {
			t.Run(tc.status+"/"+phase.name, func(t *testing.T) {
				// Every indicator token is present to start with, and another
				// source's token sits beside them: only the four may change.
				stale := func() map[string]string {
					return map[string]string{
						IndicatorWorking: GlyphWorking, IndicatorBlocked: GlyphBlocked,
						IndicatorDone: GlyphDone, IndicatorUnknown: GlyphUnknown, "jj_status": "2 changes",
					}
				}
				herdr := &fakeIndicatorHerdr{
					panes:  []*fakeTarget{{ID: "w1:p1", Workspace: "w1", Status: tc.status, Tokens: stale()}},
					spaces: []*fakeTarget{{ID: "w1", Status: tc.status, Tokens: stale()}},
				}
				painter, _, stderr := newTestPainter(t, herdr, phase.at)
				blocked, _, err := painter.paint(context.Background())
				if err != nil {
					t.Fatalf("paint = %v; stderr %q", err, stderr)
				}
				if blocked != (tc.status == "blocked") {
					t.Fatalf("paint reported blocked = %v for status %q", blocked, tc.status)
				}
				want := maps.Clone(phase.want)
				if want == nil {
					want = map[string]string{}
				}
				want["jj_status"] = "2 changes"
				for kind, target := range map[string]*fakeTarget{"pane": herdr.panes[0], "workspace": herdr.spaces[0]} {
					if !maps.Equal(target.Tokens, want) {
						t.Errorf("%s tokens = %v, want %v", kind, target.Tokens, want)
					}
				}
			})
		}
	}
}

func TestAnUnrecognisedStatusPaintsUnknownAndIsNamedOnStderrOnce(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes: []*fakeTarget{
			{ID: "w1:p1", Workspace: "w1", Status: "sleeping"},
			{ID: "w1:p2", Workspace: "w1", Status: ""},
		},
		spaces: []*fakeTarget{{ID: "w1", Status: "sleeping"}},
	}
	painter, _, stderr := newTestPainter(t, herdr, phaseOn)
	for range 2 {
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatalf("paint = %v", err)
		}
	}
	for _, target := range append(slices.Clone(herdr.panes), herdr.spaces...) {
		if want := map[string]string{IndicatorUnknown: GlyphUnknown}; !maps.Equal(target.Tokens, want) {
			t.Errorf("%s tokens = %v, want the unknown token %v", target.ID, target.Tokens, want)
		}
	}
	if got := strings.Count(stderr.String(), `"sleeping"`); got != 1 {
		t.Fatalf("stderr names the unrecognised status %d times, want once across two paints: %q", got, stderr)
	}
	if !strings.Contains(stderr.String(), `""`) {
		t.Fatalf("stderr %q does not name the empty status", stderr)
	}
}

// A pane Herdr lists without an id is named once and left unpainted; every
// other target still paints.
func TestAnIdlessPaneIsNamedOnceAndTheRestPaint(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes: []*fakeTarget{
			{ID: "", Workspace: "w1", Status: "working"},
			{ID: "w1:p2", Workspace: "w1", Status: "working"},
		},
	}
	painter, _, stderr := newTestPainter(t, herdr, phaseOn)
	for range 2 {
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatalf("paint = %v", err)
		}
	}
	if want := map[string]string{IndicatorWorking: GlyphWorking}; !maps.Equal(herdr.panes[1].Tokens, want) {
		t.Fatalf("w1:p2 tokens = %v, want %v", herdr.panes[1].Tokens, want)
	}
	want := `herdr indicators: socket /fake/herdr.sock: herdr pane.list: an entry has no pane_id (status "working"), left unpainted` + "\n"
	if stderr.String() != want {
		t.Fatalf("stderr = %q, want %q", stderr, want)
	}
}

func TestPaintWritesOnlyWhatChanged(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes: []*fakeTarget{
			{ID: "w1:p1", Workspace: "w1", Status: "working"},
			{ID: "w1:p2", Workspace: "w1", Status: "done", Tokens: map[string]string{IndicatorDone: GlyphDone}},
			{
				ID:        "w1:p3",
				Workspace: "w1",
				Status:    "idle",
				Tokens:    map[string]string{IndicatorWorking: "x", "other": "keep"},
			},
		},
		spaces: []*fakeTarget{{ID: "w1", Status: "working", Tokens: map[string]string{IndicatorWorking: GlyphWorking}}},
	}
	painter, _, _ := newTestPainter(t, herdr, phaseOn)
	if _, _, err := painter.paint(context.Background()); err != nil {
		t.Fatalf("paint = %v", err)
	}
	got := map[string]string{}
	for _, write := range herdr.writes {
		got[write.Target] = write.Tokens
	}
	want := map[string]string{"w1:p1": `{"pfm_working":"●"}`, "w1:p3": `{"pfm_working":null}`}
	if !maps.Equal(got, want) || len(herdr.writes) != 2 {
		t.Fatalf("writes = %+v, want one write for p1 and p3 only: %v", herdr.writes, want)
	}
	herdr.writes = nil
	if _, _, err := painter.paint(context.Background()); err != nil || len(herdr.writes) != 0 {
		t.Fatalf("second paint = %v with writes %+v, want none once everything matches", err, herdr.writes)
	}
}

func TestAGlyphThatDiffersFromTheTokensIsRewritten(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes: []*fakeTarget{
			{ID: "w1:p1", Workspace: "w1", Status: "done", Tokens: map[string]string{IndicatorDone: "x"}},
		},
	}
	painter, _, _ := newTestPainter(t, herdr, phaseOn)
	if _, _, err := painter.paint(context.Background()); err != nil {
		t.Fatalf("paint = %v", err)
	}
	if got := herdr.paneWrites("w1:p1"); !slices.Equal(got, []string{`{"pfm_done":"✓"}`}) {
		t.Fatalf("writes = %q, want the glyph restored", got)
	}
}

func TestAnEmptyHerdrIsNotPaintedAndIsNotBlocked(t *testing.T) {
	herdr := &fakeIndicatorHerdr{}
	painter, _, _ := newTestPainter(t, herdr, phaseOn)
	blocked, _, err := painter.paint(context.Background())
	if blocked || err != nil || len(herdr.writes) != 0 {
		t.Fatalf("paint = blocked %v, %v, writes %+v, want none of them", blocked, err, herdr.writes)
	}
	if err := painter.run(context.Background()); err != nil {
		t.Fatalf("run on an empty Herdr = %v, want nil", err)
	}
}

func TestARefusedTargetIsLoggedAndThePaintGoesOn(t *testing.T) {
	for _, kind := range []string{targetPane, targetWorkspace} {
		t.Run(kind, func(t *testing.T) {
			id := "w1:p1"
			if kind == targetWorkspace {
				id = "w1"
			}
			herdr := &fakeIndicatorHerdr{
				panes: []*fakeTarget{
					{ID: "w1:p1", Workspace: "w1", Status: "working"},
					{ID: "w1:p2", Workspace: "w1", Status: "working"},
				},
				spaces: []*fakeTarget{{ID: "w1", Status: "working"}, {ID: "w2", Status: "working"}},
				failTo: map[string]error{
					id: &Refusal{Request: kind + ".report_metadata", Code: kind + "_not_found", Message: "gone"},
				},
			}
			painter, _, stderr := newTestPainter(t, herdr, phaseOn)
			if _, _, err := painter.paint(context.Background()); err != nil {
				t.Fatalf("paint = %v, want a missing target to be logged only", err)
			}
			want := map[string]string{targetPane: "herdr indicators: socket /fake/herdr.sock: pane w1:p1: herdr refused pane.report_metadata: pane_not_found: gone\n", targetWorkspace: "herdr indicators: socket /fake/herdr.sock: workspace w1: herdr refused workspace.report_metadata: workspace_not_found: gone\n"}[kind]
			if got := stderr.String(); got != want {
				t.Fatalf("stderr = %q, want %q", got, want)
			}
			// A target Herdr says is gone is a lifecycle outcome: one INFO row,
			// never a reporter error.
			path := filepath.Join(painter.lockDir, "indicators"+ErrorLogSuffix)
			logged, err := os.ReadFile(path)
			if _, row, _ := strings.Cut(string(logged), "\t"); err != nil || row != "INFO\t"+want {
				t.Fatalf("%s row = %q (%v), want %q", path, row, err, "INFO\t"+want)
			}
			if records, err := RecentErrors(painter.lockDir, time.Time{}); err != nil || len(records) != 0 {
				t.Fatalf("reporter errors = %+v (%v), want none", records, err)
			}
			if len(herdr.panes[1].Tokens) != 1 || len(herdr.spaces[1].Tokens) != 1 {
				t.Fatalf("p2 %v and w2 %v must still be painted", herdr.panes[1].Tokens, herdr.spaces[1].Tokens)
			}
		})
	}
}

func TestMetadataRefusalsFailPaint(t *testing.T) {
	wants := map[string]string{
		targetPane + "/metadata_token_limit":                "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: metadata_token_limit: refused",
		targetPane + "/metadata_sequence_source_limit":      "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: metadata_sequence_source_limit: refused",
		targetPane + "/invalid_metadata_source":             "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: invalid_metadata_source: refused",
		targetPane + "/invalid_metadata_token":              "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: invalid_metadata_token: refused",
		targetPane + "/invalid_metadata_ttl":                "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: invalid_metadata_ttl: refused",
		targetPane + "/invalid_metadata_request":            "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: invalid_metadata_request: refused",
		targetPane + "/workspace_not_found":                 "herdr indicators: paint pane w1:p1: herdr refused pane.report_metadata: workspace_not_found: refused",
		targetWorkspace + "/metadata_token_limit":           "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: metadata_token_limit: refused",
		targetWorkspace + "/metadata_sequence_source_limit": "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: metadata_sequence_source_limit: refused",
		targetWorkspace + "/invalid_metadata_source":        "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: invalid_metadata_source: refused",
		targetWorkspace + "/invalid_metadata_token":         "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: invalid_metadata_token: refused",
		targetWorkspace + "/invalid_metadata_ttl":           "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: invalid_metadata_ttl: refused",
		targetWorkspace + "/invalid_metadata_request":       "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: invalid_metadata_request: refused",
		targetWorkspace + "/pane_not_found":                 "herdr indicators: paint workspace w1: herdr refused workspace.report_metadata: pane_not_found: refused",
	}
	for _, kind := range []string{targetPane, targetWorkspace} {
		codes := []string{
			"metadata_token_limit", "metadata_sequence_source_limit", "invalid_metadata_source",
			"invalid_metadata_token", "invalid_metadata_ttl", "invalid_metadata_request",
		}
		otherNotFound := "pane_not_found"
		if kind == targetPane {
			otherNotFound = "workspace_not_found"
		}
		for _, code := range append(codes, otherNotFound) {
			t.Run(kind+"/"+code, func(t *testing.T) {
				id := "w1:p1"
				if kind == targetWorkspace {
					id = "w1"
				}
				herdr := &fakeIndicatorHerdr{
					panes:  []*fakeTarget{{ID: "w1:p1", Workspace: "w1", Status: "working"}},
					spaces: []*fakeTarget{{ID: "w1", Status: "working"}},
					failTo: map[string]error{
						id: &Refusal{Request: kind + ".report_metadata", Code: code, Message: "refused"},
					},
				}
				painter, _, _ := newTestPainter(t, herdr, phaseOn)
				_, _, err := painter.paint(context.Background())
				var refusal *Refusal
				if got := fmt.Sprint(
					err,
				); !errors.As(err, &refusal) || refusal.Code != code ||
					got != wants[kind+"/"+code] {
					t.Fatalf("paint = %q, want %q", got, wants[kind+"/"+code])
				}
			})
		}
	}
}

func TestAWriteThatCannotReachHerdrFailsThePaintWithItsContext(t *testing.T) {
	herdr := &fakeIndicatorHerdr{
		panes:  []*fakeTarget{{ID: "w1:p1", Workspace: "w1", Status: "working"}},
		failTo: map[string]error{"w1:p1": errors.New("write: broken pipe")},
	}
	painter, _, _ := newTestPainter(t, herdr, phaseOn)
	_, _, err := painter.paint(context.Background())
	if err == nil || err.Error() != "herdr indicators: paint pane w1:p1: write: broken pipe" {
		t.Fatalf("paint = %v, want the pane and the cause", err)
	}
}

func TestMalformedListsAreErrors(t *testing.T) {
	for name, tc := range map[string]struct{ panes, spaces, want string }{
		"pane type":      {`{"type":"nope","panes":[]}`, `{"type":"workspace_list","workspaces":[]}`, "herdr pane.list: result type \"nope\", want pane_list"},
		"workspace type": {`{"type":"pane_list","panes":[]}`, `{"type":"x","workspaces":[]}`, "herdr workspace.list: result type \"x\", want workspace_list"},
		"pane not json":  {`[1`, `{"type":"workspace_list","workspaces":[]}`, "herdr pane.list: decode result \"[1\": unexpected end of JSON input"},
	} {
		t.Run(name, func(t *testing.T) {
			targets, _, err := decodeIndicatorTargets(json.RawMessage(tc.panes), json.RawMessage(tc.spaces))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("decode = %v, %v, want an error naming %q", targets, err, tc.want)
			}
		})
	}
}

func TestDecodeReadsPanesThenWorkspacesWithAbsentTokensEmpty(t *testing.T) {
	// An entry with no id cannot be painted: it is named, and the rest still are.
	targets, skipped, err := decodeIndicatorTargets(
		json.RawMessage(
			`{"type":"pane_list","panes":[{"agent_status":"idle"},{"pane_id":"w1:p1","workspace_id":"w1","agent_status":"blocked","tokens":{"pfm_blocked":"●"},"agent":"claude"}]}`,
		),
		json.RawMessage(
			`{"type":"workspace_list","workspaces":[{"workspace_id":"w1","label":"x","agent_status":"done"},{"agent_status":"working"}]}`,
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	wantSkipped := []string{
		`herdr pane.list: an entry has no pane_id (status "idle")`,
		`herdr workspace.list: an entry has no workspace_id (status "working")`,
	}
	if !slices.Equal(skipped, wantSkipped) {
		t.Fatalf("skipped = %q, want %q", skipped, wantSkipped)
	}
	want := []indicatorTarget{
		{kind: "pane", id: "w1:p1", status: "blocked", tokens: map[string]string{IndicatorBlocked: GlyphBlocked}},
		{kind: "workspace", id: "w1", status: "done"},
	}
	if len(targets) != 2 || targets[0].kind != "pane" || targets[0].id != "w1:p1" || targets[0].status != "blocked" ||
		!maps.Equal(targets[0].tokens, want[0].tokens) || targets[1].kind != "workspace" || targets[1].id != "w1" ||
		targets[1].status != "done" || len(targets[1].tokens) != 0 {
		t.Fatalf("targets = %+v, want %+v", targets, want)
	}
}

func TestTokenReportLinesAreExactlyHerdrsRequests(t *testing.T) {
	set, unset := "●", (*string)(nil)
	for _, tc := range []struct {
		report tokenReport
		want   string
	}{
		{
			tokenReport{indicatorTarget{kind: "pane", id: "w1:p1"}, map[string]*string{IndicatorWorking: &set, IndicatorBlocked: unset}, 7},
			`{"id":"pfm-7","method":"pane.report_metadata","params":{"pane_id":"w1:p1","source":"pfm-indicators","tokens":{"pfm_blocked":null,"pfm_working":"●"}}}`,
		},
		{
			tokenReport{indicatorTarget{kind: "workspace", id: "w2"}, map[string]*string{IndicatorDone: unset}, 8},
			`{"id":"pfm-8","method":"workspace.report_metadata","params":{"workspace_id":"w2","source":"pfm-indicators","tokens":{"pfm_done":null}}}`,
		},
	} {
		line, err := tc.report.Line()
		if err != nil || string(line) != tc.want {
			t.Errorf("Line = %s, %v\nwant   %s", line, err, tc.want)
		}
	}
	for _, report := range []tokenReport{
		{indicatorTarget{kind: "pane"}, map[string]*string{IndicatorDone: &set}, 1},
		{indicatorTarget{kind: "pane", id: "w1:p1"}, nil, 1},
		{indicatorTarget{kind: "tab", id: "t1"}, map[string]*string{IndicatorDone: &set}, 1},
	} {
		if line, err := report.Line(); err == nil {
			t.Errorf("Line(%+v) = %s, want an error for a missing id, no tokens or an unknown kind", report, line)
		}
	}
}

func TestNonFleetPanesAreNotIndicatorCandidates(t *testing.T) {
	for _, status := range []string{"unknown", "", "working", "blocked", "done", "idle"} {
		for _, at := range []time.Time{phaseOn, phaseOff} {
			t.Run(fmt.Sprint(status, "/", at.UnixMilli()), func(t *testing.T) {
				server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: status}}}
				painter, stepping, stderr := newTestPainter(t, server, at)
				proofs := 0
				painter.provePane = func(context.Context, string, string) error { proofs++; return ErrNotFleetPane }
				for tick := range 4 {
					// The first paint reads fresh; the blink ticks after it reuse its not-fleet proof.
					blocked, wrote, err := painter.paintFrom(context.Background(), tick == 0, tick == 0)
					if err != nil || blocked || wrote || painter.hasDone || stderr.Len() != 0 {
						t.Fatalf("non-fleet pane became a candidate: blocked=%t wrote=%t done=%t err=%v stderr=%q",
							blocked, wrote, painter.hasDone, err, stderr)
					}
					stepping.now = stepping.now.Add(blinkHalfPeriod)
				}
				if len(server.writes) != 0 || len(painter.unproved) != 0 {
					t.Fatalf("non-fleet pane was painted or memoized as unproved: writes=%v memo=%v",
						server.writes, painter.unproved)
				}
				// An idle pane needing no write is never proved; any other is proved once within unprovedReprove.
				if wantProofs := map[bool]int{true: 0, false: 1}[status == "idle"]; proofs != wantProofs {
					t.Fatalf("status %q: proofs %d over 4 paints, want %d", status, proofs, wantProofs)
				}
				// A wrapper or picker that starts a chat is reconsidered, never
				// permanently excluded by the earlier non-fleet observation.
				painter.provePane = allowPaneProof
				_, wrote, err := painter.paint(context.Background())
				want, _ := wantedIndicators(status, TabTick(stepping.now.UnixMilli())%2 == 0)
				if err != nil || wrote != (len(want) != 0) || !maps.Equal(server.panes[0].Tokens, want) {
					t.Fatalf("newly proved fleet pane did not reconcile: wrote=%t err=%v tokens=%v want=%v",
						wrote, err, server.panes[0].Tokens, want)
				}
			})
		}
	}
}

func TestNoOpPaintCachesProofButNeverAuthorizesWrites(t *testing.T) {
	server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: "done"}}}
	painter, stepping, _ := newTestPainter(t, server, phaseOn)
	proofs := 0
	painter.provePane = func(context.Context, string, string) error { proofs++; return nil }
	paint := func() {
		t.Helper()
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for range 4 {
		paint()
		stepping.now = stepping.now.Add(blinkHalfPeriod)
	}
	if proofs != 1 || len(server.paneWrites("w1:p1")) != 1 {
		t.Fatalf("no-op paints of a done pane repeatedly proved ownership: proofs=%d writes=%v", proofs, server.writes)
	}
	stepping.now = stepping.now.Add(unprovedReprove)
	paint()
	if proofs != 2 {
		t.Fatalf("expired classification did not reprove: %d", proofs)
	}
	server.setStatus("working")
	paint()
	if proofs != 3 {
		t.Fatalf("changed status did not reprove: %d", proofs)
	}
	// A token difference requires fresh proof even within the cache interval.
	server.panes[0].Tokens = nil
	paint()
	if proofs != 4 || len(server.paneWrites("w1:p1")) != 3 {
		t.Fatalf("cached proof authorized a write: proofs=%d writes=%v", proofs, server.writes)
	}
	// A working or idle pane needing no write keeps no blinker alive, so its proof would change nothing.
	for _, status := range []string{"working", "idle", "idle"} {
		server.setStatus(status)
		stepping.now = stepping.now.Add(unprovedReprove)
		paint()
	}
	if proofs != 5 || len(server.paneWrites("w1:p1")) != 4 {
		t.Fatalf("a no-op working or idle pane was proved: proofs=%d writes=%v, want 5 proofs (the idle clear's)",
			proofs, server.writes)
	}
}

func TestNonFleetClassificationRetainsPriorWarningWithoutSuppressingRetry(t *testing.T) {
	server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: "working"}}}
	painter, stepping, stderr := newTestPainter(t, server, phaseOn)
	proofErr := errors.New("probe failed")
	proofs := 0
	painter.provePane = func(context.Context, string, string) error { proofs++; return proofErr }
	paint := func() {
		t.Helper()
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	paint()
	stepping.now = stepping.now.Add(unprovedReprove)
	proofErr = ErrNotFleetPane
	paint()
	proofErr = errors.New("probe failed again")
	paint() // Positive absence must not defer a newly started chat's proof.
	if got, want := stderr.String(), "herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: probe failed\n"; proofs != 3 ||
		got != want {
		t.Fatalf("proofs %d, stderr = %q, want %q", proofs, got, want)
	}
	stepping.now = stepping.now.Add(unprovedReprove)
	proofErr = nil
	paint()
	if len(painter.unproved) != 0 || len(server.paneWrites("w1:p1")) != 1 {
		t.Fatalf("successful proof did not recover: memo=%v writes=%v", painter.unproved, server.writes)
	}
}

func TestIndicatorsWithoutOwnershipLeavePanesUntouched(t *testing.T) {
	for _, clearing := range []bool{false, true} {
		t.Run(fmt.Sprint("clear=", clearing), func(t *testing.T) {
			server := &fakeIndicatorHerdr{
				panes: []*fakeTarget{
					{
						ID:        "w1:p1",
						Workspace: "w1",
						Status:    "working",
						Tokens:    map[string]string{IndicatorDone: GlyphDone},
					},
				},
				spaces: []*fakeTarget{
					{ID: "w1", Status: "working", Tokens: map[string]string{IndicatorDone: GlyphDone}},
				},
			}
			painter, _, stderr := newTestPainter(t, server, phaseOn)
			painter.provePane = nil
			var err error
			if clearing {
				err = painter.clear(context.Background())
			} else {
				_, _, err = painter.paint(context.Background())
			}
			if clearing {
				if err == nil ||
					err.Error() != "pane ownership unproved: pane w1:p1: ownership unproved: no pane proof configured" {
					t.Fatalf("clear must return its unproved state: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(server.paneWrites("w1:p1")) != 0 ||
				stderr.String() != "herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: ownership unproved: no pane proof configured\n" {
				t.Fatalf("unproved pane was acted on or unnamed: writes=%v stderr=%s", server.writes, stderr)
			}
			if _, ok := server.spaces[0].Tokens[IndicatorDone]; ok {
				t.Fatal("workspace metadata must still reconcile")
			}
		})
	}
}

func TestIndicatorProofIsFreshForPaintAndClear(t *testing.T) {
	server := &fakeIndicatorHerdr{
		panes:  []*fakeTarget{{ID: "w1:p1", Status: "working"}, {ID: "w1:p2", Status: "working"}},
		spaces: []*fakeTarget{{ID: "w1", Status: "working"}},
	}
	painter, _, stderr := newTestPainter(t, server, phaseOn)
	proved := map[string]int{}
	painter.provePane = func(_ context.Context, socket, pane string) error {
		if socket != painter.socket {
			t.Fatalf("proof socket=%s", socket)
		}
		proved[pane]++
		if pane == "w1:p1" && proved[pane] > 1 {
			return errors.New("supervisor retired")
		}
		return nil
	}
	if _, _, err := painter.paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A tab whose owner cannot be proved never stops the panes' clear.
	painter.tabObservations = []TabDecoration{{
		Tab: "w1:t9", Pane: "w1:p9", Terminal: "term9", Identity: "s9",
		Validate: func(context.Context) (bool, error) { return false, errors.New("bridge client gone") },
	}}
	err := painter.clear(context.Background())
	if err == nil || !strings.Contains(err.Error(), "supervisor retired") ||
		!strings.Contains(err.Error(), "bridge client gone") {
		t.Fatalf("clear must retain its tab and ownership failures for retry: %v", err)
	}
	if proved["w1:p1"] != 2 || proved["w1:p2"] != 2 || len(server.paneWrites("w1:p1")) != 1 ||
		len(server.paneWrites("w1:p2")) != 2 ||
		!strings.Contains(stderr.String(), "supervisor retired") {
		t.Fatalf("proofs=%v writes=%v stderr=%s", proved, server.writes, stderr)
	}
	if len(server.spaces[0].Tokens) != 0 {
		t.Fatal("workspace must clear despite unproved pane")
	}
}

// TestAnUnprovedPaneIsNamedOnceAndReprovedOnlyOnChange pins the hot path: a
// blinking pane pfm cannot prove costs one proof and one diagnostic, not one
// per half-second tick; a status change or the reprove interval proves it
// again, and a proof that succeeds paints it at once.
func TestAnUnprovedPaneIsNamedOnceAndReprovedOnlyOnChange(t *testing.T) {
	server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: "blocked"}}}
	painter, stepping, stderr := newTestPainter(t, server, phaseOn)
	proofs, owned := 0, false
	painter.provePane = func(context.Context, string, string) error {
		proofs++
		if owned {
			return nil
		}
		return errors.New("no durable owner")
	}
	paint := func() {
		t.Helper()
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatal(err)
		}
		stepping.now = stepping.now.Add(blinkHalfPeriod)
	}
	for range 4 {
		paint()
	}
	if proofs != 1 || strings.Count(stderr.String(), "ownership unproved") != 1 {
		t.Fatalf("4 ticks over one unproved blocked pane: proofs=%d stderr=%s", proofs, stderr)
	}
	server.setStatus("working")
	paint()
	if proofs != 2 || strings.Count(stderr.String(), "ownership unproved") != 2 {
		t.Fatalf("a status change must re-prove and name the new state once: proofs=%d stderr=%s", proofs, stderr)
	}
	stepping.now = stepping.now.Add(unprovedReprove)
	paint()
	if proofs != 3 || strings.Count(stderr.String(), "ownership unproved") != 2 {
		t.Fatalf("a periodic failed proof must not re-name the same state: proofs=%d stderr=%s", proofs, stderr)
	}
	stepping.now = stepping.now.Add(unprovedReprove)
	owned = true
	paint()
	if proofs != 4 || len(server.paneWrites("w1:p1")) != 1 {
		t.Fatalf("past the interval a proved pane is painted: proofs=%d writes=%v", proofs, server.writes)
	}
}

// TestAnUnprovedPaneIsNamedOncePerServerStart pins the naming across
// processes: each hook-fired painter is a new process, so the memo of the
// panes already named lives in the lock directory per socket, keyed by the
// Herdr server's start. A later painter of the same server re-proves the pane
// past the interval without naming it again; a restarted server names it anew.
func TestAnUnprovedPaneIsNamedOncePerServerStart(t *testing.T) {
	server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: "blocked"}}}
	first, stepping, firstErr := newTestPainter(t, server, phaseOn)
	proofs := 0
	unproved := func(context.Context, string, string) error {
		proofs++
		return errors.New("no durable owner")
	}
	painterOf := func(start int64, at time.Time) (*indicatorPainter, *bytes.Buffer) {
		painter, clock, stderr := newTestPainter(t, server, at)
		painter.lockDir, painter.provePane = first.lockDir, unproved
		painter.serverStart = func() (int64, error) { return start, nil }
		clock.now = at
		return painter, stderr
	}
	first.provePane = unproved
	first.serverStart = func() (int64, error) { return 1, nil }
	if _, _, err := first.paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	later := stepping.now.Add(unprovedReprove)
	second, secondErr := painterOf(1, later)
	if _, _, err := second.paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if proofs != 2 || strings.Count(firstErr.String()+secondErr.String(), "ownership unproved") != 1 {
		t.Fatalf("a second painter of the same server must re-prove, not re-name: proofs=%d stderr=%q+%q",
			proofs, firstErr, secondErr)
	}
	// A whole period on: the blink's on-phase again, so the pane wants a write.
	soon, soonErr := painterOf(1, later.Add(2*blinkHalfPeriod))
	if _, _, err := soon.paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if proofs != 2 || soonErr.Len() != 0 {
		t.Fatalf("within the interval another painter skips the pane: proofs=%d stderr=%q", proofs, soonErr)
	}
	restarted, restartedErr := painterOf(2, later.Add(2*blinkHalfPeriod))
	if _, _, err := restarted.paint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if proofs != 3 || strings.Count(restartedErr.String(), "ownership unproved") != 1 {
		t.Fatalf("a restarted server names the pane anew: proofs=%d stderr=%q", proofs, restartedErr)
	}
}

func TestPaneProofLifecycleOutcomesStayUnnamedUntilItsProofFails(t *testing.T) {
	server := &fakeIndicatorHerdr{panes: []*fakeTarget{{ID: "w1:p1", Status: "working"}}}
	painter, _, stderr := newTestPainter(t, server, phaseOn)
	proofErr := fmt.Errorf("herdr seat seat-restored ownership unproved: %w", ErrSeatUnbound)
	proofs := 0
	painter.provePane = func(context.Context, string, string) error { proofs++; return proofErr }
	paint := func() {
		t.Helper()
		if _, _, err := painter.paint(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	paint()
	if proofs != 1 || stderr.String() != "" || len(painter.unproved) != 0 || len(server.paneWrites("w1:p1")) != 0 {
		t.Fatalf(
			"unbound pane: proofs=%d stderr=%q memo=%v writes=%v, want 1 proof, nothing named, remembered or written",
			proofs,
			stderr,
			painter.unproved,
			server.writes,
		)
	}
	// Herdr stalling past its deadline, or the seat's row changing under the proof, is proved afresh at
	// the next paint: an INFO row, never a reporter error, never remembered.
	stall := &net.OpError{Op: "read", Net: "unix", Err: os.ErrDeadlineExceeded}
	for _, step := range []struct {
		proof error
		want  string
	}{
		{
			fmt.Errorf("herdr seat seat-restored ownership unproved: prove seat seat-restored pane.list: %w", stall),
			"herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr seat seat-restored ownership unproved: prove seat seat-restored pane.list: read unix: i/o timeout\n",
		},
		{
			fmt.Errorf("herdr seat seat-restored ownership unproved: persist proved seat seat-restored: %w", ErrOwnershipStale),
			"herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr seat seat-restored ownership unproved: persist proved seat seat-restored: seat changed during its proof\n",
		},
	} {
		proofErr = step.proof
		stderr.Reset()
		paint()
		if stderr.String() != step.want || len(painter.unproved) != 0 {
			t.Fatalf("transient proof: stderr = %q memo=%v, want %q and nothing remembered",
				stderr, painter.unproved, step.want)
		}
	}
	path := filepath.Join(painter.lockDir, "indicators"+ErrorLogSuffix)
	logged, err := os.ReadFile(path)
	var rows []string
	for _, line := range strings.SplitAfter(string(logged), "\n") {
		if _, row, found := strings.Cut(line, "\t"); found {
			rows = append(rows, row)
		}
	}
	wantRows := []string{
		"INFO\therdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr seat seat-restored ownership unproved: prove seat seat-restored pane.list: read unix: i/o timeout\n",
		"INFO\therdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr seat seat-restored ownership unproved: persist proved seat seat-restored: seat changed during its proof\n",
	}
	if err != nil || !slices.Equal(rows, wantRows) {
		t.Fatalf("%s rows = %q (%v), want %q", path, rows, err, wantRows)
	}
	// A proof cut short by the painter's shutdown is no fault: stderr alone, nothing logged or remembered.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	proofErr = fmt.Errorf("herdr ownership unproved: read durable owners: %w", context.Canceled)
	stderr.Reset()
	_, _, _ = painter.paint(cancelled)
	const stopping = "herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr ownership unproved: read durable owners: context canceled\n"
	if again, err := os.ReadFile(path); stderr.String() != stopping || err != nil || !bytes.Equal(again, logged) ||
		len(painter.unproved) != 0 {
		t.Fatalf("cancelled proof: stderr = %q memo=%v %s=%q (%v), want %q and the log unchanged",
			stderr, painter.unproved, path, again, err, stopping)
	}
	if records, err := RecentErrors(painter.lockDir, time.Time{}); err != nil || len(records) != 0 {
		t.Fatalf("reporter errors = %+v (%v), want none", records, err)
	}
	// Past its birth window the same pane's proof fails for real: it is named at once, its status unchanged.
	proofErr = errors.New("herdr seat seat-restored ownership unproved: supervisor retired or unbound pane absent")
	stderr.Reset()
	paint()
	if want := "herdr indicators: socket /fake/herdr.sock: pane w1:p1 ownership unproved: herdr seat seat-restored ownership unproved: supervisor retired or unbound pane absent\n"; proofs != 5 ||
		stderr.String() != want {
		t.Fatalf("proofs %d, stderr = %q, want %q", proofs, stderr, want)
	}
}
