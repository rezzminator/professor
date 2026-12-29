package costledger

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const sessionA = "00000000-0000-4000-8000-0000000000a1"

func micros(v int64) *int64 { return &v }

func row(id, join string, cost *int64) Row {
	return Row{
		RequestID: id, TS: "2026-10-09T18:27:28.025Z", SessionID: sessionA, QuerySource: "repl_main_thread",
		Model: "claude-opus-5-5", InputTokens: 2, OutputTokens: 323, CacheReadTokens: 76447,
		CacheCreationTokens: 15924, CostUSDMicros: cost, Speed: "normal", Effort: "medium", Join: join,
	}
}

func appendAll(t *testing.T, dir string, rows ...Row) {
	t.Helper()
	for index := range rows {
		if err := Append(dir, rows[index]); err != nil {
			t.Fatal(err)
		}
	}
}

func ledgerOf(t *testing.T, dir string) Ledger {
	t.Helper()
	ledger, err := ForSession(dir, sessionA)
	if err != nil {
		t.Fatal(err)
	}
	return ledger
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAppendWritesTheContractLineInKeyOrderWithPrivateModes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ledger")
	appendAll(
		t,
		dir,
		row("req_1", JoinLogSpan, micros(149149)),
		Row{RequestID: "req_2", SessionID: sessionA, Join: JoinSpan},
	)
	file := filepath.Join(dir, sessionA+".jsonl")
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"request_id":"req_1","ts":"2026-10-09T18:27:28.025Z","session_id":"` + sessionA + `","agent_id":"","parent_agent_id":"",` +
		`"query_source":"repl_main_thread","model":"claude-opus-5-5","input_tokens":2,"output_tokens":323,"cache_read_tokens":76447,` +
		`"cache_creation_tokens":15924,"cost_usd_micros":149149,"speed":"normal","effort":"medium","join":"log+span"}` + "\n" +
		`{"request_id":"req_2","ts":"","session_id":"` + sessionA + `","agent_id":"","parent_agent_id":"","query_source":"","model":"",` +
		`"input_tokens":0,"output_tokens":0,"cache_read_tokens":0,"cache_creation_tokens":0,"cost_usd_micros":null,"speed":"","effort":"","join":"span"}` + "\n"
	if string(got) != want {
		t.Fatalf("ledger bytes\n got %s\nwant %s", got, want)
	}
	for path, mode := range map[string]os.FileMode{dir: 0o700, file: 0o600} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s mode = %v, %v; want %v", path, info.Mode().Perm(), err, mode)
		}
	}
}

func TestSessionIDMustBeSafeBeforeAnyPathJoin(t *testing.T) {
	bad := []string{"", ".", "..", "../escape", "a/b", `a\b`, "a b", "a\x00b", "é", strings.Repeat("a", 129), "a\nb"}
	for _, id := range bad {
		if ValidSessionID(id) {
			t.Errorf("ValidSessionID(%q) = true", id)
		}
		if path, err := Path(t.TempDir(), id); err == nil {
			t.Errorf("Path(%q) = %q, want an error", id, path)
		}
		if _, err := ForSession(t.TempDir(), id); err == nil {
			t.Errorf("ForSession(%q) must not return another scope's data", id)
		}
		if err := Append(t.TempDir(), Row{RequestID: "r", SessionID: id}); id != "" && err == nil {
			t.Errorf("Append with session %q succeeded", id)
		}
	}
	for _, id := range []string{sessionA, "a", "A.b_c-d", strings.Repeat("a", 128)} {
		if !ValidSessionID(id) {
			t.Errorf("ValidSessionID(%q) = false", id)
		}
	}
}

func TestUnattributedKeepsObservationsAndDeduplicatesOnlyRealIdentity(t *testing.T) {
	dir := t.TempDir()
	for _, id := range []string{"", "", "req_bg", "req_bg"} {
		r := row(id, JoinLog, micros(50))
		r.SessionID = ""
		appendAll(t, dir, r)
	}
	ledger, err := Unattributed(dir)
	if err != nil || ledger.Faults != 0 || len(ledger.Rows) != 3 || Sum(ledger.Rows).Micros != 150 {
		t.Fatalf("unattributed ledger = %+v, %v; want two observations and one deduped request", ledger, err)
	}
	for _, ids := range [][2]string{{"", ""}, {strings.Repeat("0", 32), strings.Repeat("0", 16)}, {"bad", "bad"}} {
		if got := (Row{TraceID: ids[0], SpanID: ids[1]}).Identity(); got != "" {
			t.Errorf("invalid trace identity %v = %q", ids, got)
		}
	}
}

func TestSessionObservationsStayOutsideLegacyLedgers(t *testing.T) {
	dir := t.TempDir()
	appendAll(t, dir, row("", JoinLog, micros(25)))
	ids, _, err := SessionIDs(dir)
	if err != nil || len(ids) != 1 || ids[0] != sessionA {
		t.Fatalf("observation-only sessions = %v, %v", ids, err)
	}
	legacy, err := Path(dir, sessionA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("request-less observation reached legacy reader: %v", err)
	}
	appendAll(t, dir, row("req_real", JoinLog, micros(50)))
	ledger := ledgerOf(t, dir)
	if !ledger.Present || ledger.Faults != 0 || len(ledger.Rows) != 2 || Sum(ledger.Rows).Micros != 75 {
		t.Fatalf("combined ledger = %+v", ledger)
	}
	ids, _, err = SessionIDs(dir)
	if err != nil || len(ids) != 1 {
		t.Fatalf("duplicate session discovery = %v, %v", ids, err)
	}
	observations := ObservationsDir(dir)
	observation, err := Path(observations, sessionA)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-100 * 24 * time.Hour)
	if err := os.Chtimes(observation, old, old); err != nil {
		t.Fatal(err)
	}
	if removed, err := Prune(dir, time.Now(), 90*24*time.Hour); err != nil || removed != 1 {
		t.Fatalf("prune observations = %d, %v", removed, err)
	}
	if err := os.Remove(observations); err != nil {
		t.Fatal(err)
	}
	writeFile(t, observations, "")
	if _, _, err := SessionIDs(dir); err == nil {
		t.Fatal("unreadable observations rendered as absent")
	}
}

// A .jsonl file whose name is no session id is no ledger, and is named as left out instead of
// vanishing from the listing.
func TestSessionIDsNameTheFilesTheirNamesLeaveOut(t *testing.T) {
	dir := t.TempDir()
	appendAll(t, dir, row("req_1", JoinLog, micros(25)))
	foreign := filepath.Join(dir, "my session.jsonl")
	writeFile(t, foreign, "")
	ids, skipped, err := SessionIDs(dir)
	if err != nil || len(ids) != 1 || ids[0] != sessionA || len(skipped) != 1 || skipped[0] != foreign {
		t.Fatalf("SessionIDs = %v skipped %v, %v; want %s listed and %s left out",
			ids, skipped, err, sessionA, foreign)
	}
}

// A join label only ranks the lines of one request: a request-less row with a label no join names
// is still written and read, ranking below every real join.
func TestARequestlessRowWithAnUnknownJoinIsStillWritten(t *testing.T) {
	dir := t.TempDir()
	for _, join := range []string{"mystery", ""} {
		if err := Append(dir, row("", join, micros(3))); err != nil {
			t.Fatalf("Append refused a request-less row with join %q: %v", join, err)
		}
	}
	ledger := ledgerOf(t, dir)
	if ledger.Faults != 0 || len(ledger.Rows) != 2 || ledger.Rows[0].Join != "mystery" ||
		ledger.Rows[1].Join != "" || Sum(ledger.Rows).Micros != 6 {
		t.Fatalf("ledger = %+v; want both rows read back with no fault", ledger)
	}
}

func TestConcurrentAppendsNeverInterleaveALine(t *testing.T) {
	dir := t.TempDir()
	const writers, per = 8, 40
	var wg sync.WaitGroup
	// A writer that finds the file locked polls on the process clock.
	fake := clock.NewFake(time.Unix(0, 0))
	testwait.ProcessClock(t, fake)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				r := row(
					"req_"+strings.Repeat("x", 3000)+string(rune('a'+w))+"_"+string(rune('a'+i%26)),
					JoinLog,
					micros(1),
				)
				if err := Append(dir, r); err != nil {
					t.Error(err)
				}
			}
		}(w)
	}
	testwait.Drive(t, "every append to land", fake, wg.Wait)
	data, err := os.ReadFile(filepath.Join(dir, sessionA+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	if len(lines) != writers*per {
		t.Fatalf("%d lines, want %d", len(lines), writers*per)
	}
	for n, line := range lines {
		var r Row
		if err := json.Unmarshal(line, &r); err != nil {
			t.Fatalf("line %d is not one intact JSON object: %v", n, err)
		}
	}
}

func TestReadDedupesByBestJoinThenLaterLine(t *testing.T) {
	dir := t.TempDir()
	appendAll(t, dir,
		row("req_a", JoinSpan, nil),
		row("req_b", JoinLog, micros(10)),
		row("req_a", JoinLogSpan, micros(30)),
		row("req_b", JoinLog, micros(11)),
		row("req_c", JoinLogSpan, micros(50)),
		row("req_c", JoinLog, micros(99)),
	)
	ledger := ledgerOf(t, dir)
	type kept struct {
		id, join string
		cost     int64
	}
	var got []kept
	for _, r := range ledger.Rows {
		got = append(got, kept{r.RequestID, r.Join, *r.CostUSDMicros})
	}
	want := []kept{{"req_a", JoinLogSpan, 30}, {"req_b", JoinLog, 11}, {"req_c", JoinLogSpan, 50}}
	if !slices.Equal(got, want) || !ledger.Present || ledger.Faults != 0 {
		t.Fatalf("ledger = %+v, rows %v, want %v", ledger, got, want)
	}
}

func TestReadCountsAFaultForATornTailAndIgnoresUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	good, err := json.Marshal(row("req_1", JoinLog, micros(7)))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, sessionA+".jsonl"), string(good)+"\n"+
		`{"request_id":"req_2","session_id":"`+sessionA+`","cost_usd_micros":5,"join":"log","future_key":{"x":1}}`+"\n"+
		"not json at all\n"+
		`{"request_id":"req_3","ts":"2026`)
	if ledger := ledgerOf(t, dir); len(ledger.Rows) != 2 || ledger.Faults != 2 {
		t.Fatalf("rows=%d faults=%d, want 2 rows and 2 faults", len(ledger.Rows), ledger.Faults)
	}
}

func TestAppendAfterATornRowKeepsTheNewRowWhole(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, sessionA+".jsonl"), `{"request_id":"req_torn","ts":"2026`)
	appendAll(t, dir, row("req_new", JoinLog, micros(9)))
	ledger := ledgerOf(t, dir)
	if len(ledger.Rows) != 1 || ledger.Rows[0].RequestID != "req_new" || ledger.Faults != 1 {
		t.Fatalf("rows=%+v faults=%d, want only req_new and 1 fault", ledger.Rows, ledger.Faults)
	}
}

func TestReadAMissingLedgerIsNotPresentAndNotAnError(t *testing.T) {
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "never-created")} {
		if ledger := ledgerOf(t, dir); ledger.Present || len(ledger.Rows) != 0 {
			t.Fatalf("ForSession(%s) = %+v; want not present", dir, ledger)
		}
	}
}

func TestPruneRemovesOnlyOldLedgerFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)
	files := map[string]time.Duration{
		"old.jsonl": 91 * 24 * time.Hour, "edge.jsonl": 89 * 24 * time.Hour, "fresh.jsonl": time.Hour,
		"keep.txt": 400 * 24 * time.Hour,
	}
	for name, age := range files {
		path := filepath.Join(dir, name)
		writeFile(t, path, "{}\n")
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := Prune(dir, now, 90*24*time.Hour)
	if err != nil || removed != 1 {
		t.Fatalf("Prune = %d, %v; want 1", removed, err)
	}
	for name, wantKept := range map[string]bool{"old.jsonl": false, "edge.jsonl": true, "fresh.jsonl": true, "keep.txt": true} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (err == nil) != wantKept {
			t.Errorf("%s kept = %v, want %v", name, err == nil, wantKept)
		}
	}
	if n, err := Prune(filepath.Join(dir, "missing"), now, time.Hour); err != nil || n != 0 {
		t.Fatalf("Prune of a missing dir = %d, %v; want 0, nil", n, err)
	}
}
