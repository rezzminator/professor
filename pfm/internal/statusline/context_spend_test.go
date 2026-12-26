package statusline

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const (
	spendSession = "11111111-1111-4111-8111-111111111111"
	// $8 on opus-5-5: one million tokens written to the 1-hour cache at $8.
	spendMainResponse = `{"type":"assistant","message":{"id":"m-1","model":"claude-opus-5-5","usage":` +
		`{"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}}}}`
	// $0.003 on sonnet-5-5: 1000 in at $2, 100 out at $10.
	spendChildResponse = `{"type":"assistant","message":{"id":"c-1","model":"claude-sonnet-5-5",` +
		`"content":[{"type":"tool_use","id":"t1","name":"Read"}],"usage":{"input_tokens":1000,"output_tokens":100}}}`
	spendUnpricedResponse = `{"type":"assistant","message":{"id":"u-1","model":"claude-nonesuch-9",` +
		`"usage":{"input_tokens":500,"output_tokens":50}}}`
)

// spendTranscript writes a session transcript with one sub-agent beside it; lines follow the main
// thread's response in it.
func spendTranscript(t *testing.T, child string, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	dir := filepath.Join(strings.TrimSuffix(path, ".jsonl"), "subagents")
	must(t, os.MkdirAll(dir, 0o700))
	body := spendMainResponse + "\n" + strings.Join(append(lines, ""), "\n")
	if len(lines) == 0 {
		body = spendMainResponse + "\n"
	}
	writeFile(t, path, body)
	writeFile(t, transcript.SubagentTranscript(dir, "c1"), child+"\n")
	writeFile(t, transcript.SubagentMetaPath(transcript.SubagentTranscript(dir, "c1")), `{"agentType":"rr-pro"}`)
	return path
}

func micros(value int64) *int64 { return &value }

// stampLine is a transcript line that carries only a timestamp; costStateLine is the line Claude
// Code writes at a graceful exit.
func stampLine(at string) string { return `{"type":"user","timestamp":"` + at + `"}` }

func costStateLine(usd string) string {
	return `{"type":"cost-state","sessionId":"` + spendSession + `","totalCostUSD":` + usd + `}`
}

// costStateExiting is a cost-state whose clock fields say the launch ended at exit (startTime +
// totalDuration, Claude Code's wall clock of the exit), whatever the last stamp before it says.
func costStateExiting(usd string, exitMillis int64) string {
	return `{"type":"cost-state","sessionId":"` + spendSession + `","totalCostUSD":` + usd +
		`,"totalDuration":1000,"startTime":` + strconv.FormatInt(exitMillis-1000, 10) + `}`
}

// spendRows is a ledger of this session: the main thread's one call and the
// sub-agent c1's, $8.003 together, 1.0M prompt and 5.1K output tokens.
func spendRows() []costledger.Row {
	return []costledger.Row{
		{
			RequestID:           "req_main",
			TS:                  "2026-10-09T18:00:00.000Z",
			SessionID:           spendSession,
			QuerySource:         "repl_main_thread",
			Model:               "claude-opus-5-5",
			InputTokens:         100_000,
			CacheReadTokens:     800_000,
			CacheCreationTokens: 100_000,
			OutputTokens:        5_000,
			CostUSDMicros:       micros(8_000_000),
			Join:                costledger.JoinLogSpan,
		},
		{
			RequestID: "req_c1", TS: "2026-10-09T18:00:01.000Z", SessionID: spendSession, AgentID: "c1",
			QuerySource: "agent:builtin:general-purpose", Model: "claude-sonnet-5-5", InputTokens: 1_000,
			OutputTokens: 100, CostUSDMicros: micros(3_000), Join: costledger.JoinLogSpan,
		},
	}
}

func writeSpendLedger(t *testing.T, dir string, rows []costledger.Row) {
	t.Helper()
	for index := range rows {
		if err := costledger.Append(dir, rows[index]); err != nil {
			t.Fatalf("write ledger row %s: %v", rows[index].RequestID, err)
		}
	}
}

// The main line renders exactly ONE dollar amount in every state: the ledger's session total
// when there is a ledger, Claude Code's total when there is none. A state the line must flag
// carries a marker with no amount in it, one distinct text per state.
func TestMainLineRendersOneDollarAmountInEveryState(t *testing.T) {
	// A row without a marker, ledger or child field is the ordinary launch: "on", spendRows()
	// plus extra, and the priced child.
	const (
		usual    = "Σ $8.00 · 1.0M in · 5.1K out · 1 tool"
		preLog   = "Σ $83.20 · 1.0M in · 5.1K out · 1 tool pre-ledger"
		unlogged = "Σ $37.31 · 1.0M in · 100 out · 1 tool"
		trace    = "7a87346f49bf253d079d966a1e591680"
		unmarked = "-"
	)
	at := func(clock string) string { return stampLine("2026-10-09T" + clock + "Z") }
	// resumed is a launch stamped before and after the exit whose cost-state says usd.
	resumed := func(before, usd, after string) []string { return []string{at(before), costStateLine(usd), at(after)} }
	halfLog := costledger.Row{
		TS: "2026-10-09T18:00:03.001Z", SessionID: spendSession, AgentID: costledger.UnknownAgent,
		QuerySource: "agent_summary", Model: "claude-opus-5-5", InputTokens: 10_000, OutputTokens: 1_000,
		CostUSDMicros: micros(50_000), Join: costledger.JoinLog, TraceID: trace, SpanID: "3bf5c6d39d319461",
	}
	halfSpan := costledger.Row{
		TS: "2026-10-09T18:00:03.000Z", SessionID: spendSession, AgentID: "c1", QuerySource: "agent_summary",
		Model: "claude-opus-5-5[1m]", InputTokens: 10_000, OutputTokens: 1_000,
		Join: costledger.JoinSpan, TraceID: trace, SpanID: "81196dc5ba4e3c35",
	}
	cases := []struct {
		name       string
		noLedger   bool
		extra      []costledger.Row // appended to spendRows()
		unreadable bool             // the ledger path is a directory: it cannot be read
		marker     string           // the launch's PFM_COST_LEDGER, "on" when empty, none when unmarked
		child      string           // the priced child when empty
		noPrices   bool
		noSession  bool
		claudeCost float64
		lines      []string // main transcript lines after the first response: stamps and cost-state lines
		want       string   // the line from the money bag on
	}{
		{name: "ledger equals claude code", claudeCost: 8.003, want: usual},
		{name: "ledger within the tolerance of claude code", claudeCost: 8.01, want: usual},
		{
			name:       "ledger below claude code beyond the tolerance: its total stands, nothing is flagged",
			claudeCost: 9.5, want: "Σ $9.50 · 1.0M in · 5.1K out · 1 tool",
		},
		{name: "ledger above claude code beyond the tolerance", claudeCost: 5, want: usual},
		{name: "no claude code figure: the ledger leads, nothing to compare", want: usual},
		{
			name: "a call whose cost never arrived leaves a floor", claudeCost: 8.003,
			extra: []costledger.Row{{
				RequestID: "req_late", TS: "2026-10-09T18:00:02.000Z", SessionID: spendSession, AgentID: "c1",
				QuerySource: "repl_main_thread", Join: costledger.JoinSpan,
			}},
			want: "Σ $8.00+? · 1.0M in · 5.1K out · 1 tool",
		},
		{
			name: "a call without a request id the sink wrote as a log and a span half counts once", claudeCost: 8.053,
			extra: []costledger.Row{halfLog, halfSpan}, want: "Σ $8.05 · 1.0M in · 6.1K out · 1 tool",
		},
		{
			name: "a span half without a request id and no log half leaves a floor", claudeCost: 8.003,
			extra: []costledger.Row{halfSpan}, want: "Σ $8.00+? · 1.0M in · 6.1K out · 1 tool",
		},
		{
			name: "ledger without a transcript: tools unknown", noSession: true, claudeCost: 8.003,
			want: "Σ $8.00 · 1.0M in · 5.1K out · ? tools",
		},
		{
			name: "ledger with the sink failed since: named", marker: "failed", claudeCost: 8.003,
			want: usual + " sink failed",
		},
		{
			name:       "no ledger, sink failed",
			noLedger:   true,
			marker:     "failed",
			claudeCost: 37.31,
			want:       unlogged + " sink failed",
		},
		{
			name: "no ledger, pre-empted by the user's own telemetry", noLedger: true, marker: "preempted",
			claudeCost: 37.31, want: unlogged + " ledger preempted",
		},
		{
			name:       "no ledger, switched off",
			noLedger:   true,
			marker:     "off",
			claudeCost: 37.31,
			want:       unlogged + " ledger off",
		},
		{
			name: "no ledger, transcripts price below claude code", noLedger: true, claudeCost: 37.31,
			want: unlogged + " unlogged",
		},
		{
			name: "no ledger, no launch marker, transcripts below claude code", noLedger: true, marker: unmarked,
			claudeCost: 37.31, want: unlogged + " unlogged",
		},
		{
			name: "no ledger, transcripts match claude code", noLedger: true, marker: unmarked, claudeCost: 8.003,
			want: "Σ $8.00 · 1.0M in · 100 out · 1 tool",
		},
		{
			name: "no ledger, transcripts above claude code: its total stands", noLedger: true, marker: unmarked,
			claudeCost: 5, want: "Σ $5.00 · 1.0M in · 100 out · 1 tool",
		},
		{
			name: "no ledger, no claude code figure: the logged price leads", noLedger: true, marker: unmarked,
			want: "Σ $8.00 · 1.0M in · 100 out · 1 tool",
		},
		{
			name: "no ledger, no price table: claude code's total, no gap", noLedger: true, marker: unmarked,
			noPrices: true, claudeCost: 37.31, want: unlogged,
		},
		{
			name: "no ledger, an unpriced model leaves a floor", noLedger: true, marker: unmarked,
			child: spendUnpricedResponse, claudeCost: 9, want: "Σ $9.00+? · 1.0M in · 50 out · 0 tools unlogged",
		},
		{
			name: "no ledger and no transcript: the total alone", noLedger: true, marker: unmarked, noSession: true,
			claudeCost: 3.42, want: "Σ $3.42 · ? in · ? out · ? tools",
		},
		{
			name: "no ledger, no transcript, no total", noLedger: true, marker: unmarked, noSession: true,
			want: "Σ $? · ? in · ? out · ? tools",
		},
		{
			name:       "resumed, the launch before fully ledgered: the ledger is the whole total, nothing is flagged",
			claudeCost: 8.003, lines: resumed("18:00:02.000", "8.003", "19:00:00.000"), want: usual,
		},
		{
			name:       "resumed, a call just landed and the ledger lags: claude code's total leads, nothing is flagged",
			claudeCost: 8.6,
			lines:      resumed("18:00:02.000", "8.003", "19:00:00.000"),
			want:       "Σ $8.60 · 1.0M in · 5.1K out · 1 tool",
		},
		{
			name:       "resumed, the exit stamped just before the last rows: nothing is flagged",
			claudeCost: 8.003, lines: resumed("17:59:59.000", "8.003", "19:00:00.000"), want: usual,
		},
		{
			name:       "resumed after background agents ran while the main thread was quiet: the clock fields place the exit",
			claudeCost: 8.003,
			lines:      []string{at("17:00:00.000"), costStateExiting("8.003", 1791569100000), at("19:00:00.000")},
			want:       usual,
		},
		{
			name:       "a session older than its ledger: the one dollar is the complete total, the gap is named",
			claudeCost: 83.203, lines: resumed("17:00:00.000", "75.2011", "17:59:00.000"), want: preLog,
		},
		{
			name:  "a session older than its ledger, claude code's total not yet read: the ledger plus the gap",
			lines: resumed("17:00:00.000", "75.2011", "17:59:00.000"), want: preLog,
		},
		{
			name:       "a launch that ran with no sink between two that logged: the gap is named",
			claudeCost: 18.003,
			lines: append(
				resumed("17:00:00.000", "10", "17:30:00.000"),
				resumed("18:00:02.000", "18.003", "19:00:00.000")...),
			want: "Σ $18.00 · 1.0M in · 5.1K out · 1 tool pre-ledger",
		},
		{
			name:       "a launch crashed after a healthy resume: the ledger holds what claude code lost, nothing is flagged",
			claudeCost: 8,
			lines:      resumed("18:00:00.500", "8", "18:50:00.000"),
			extra: []costledger.Row{{
				RequestID: "req_crash", TS: "2026-10-09T19:00:00.000Z", SessionID: spendSession,
				QuerySource: "repl_main_thread", CostUSDMicros: micros(2_000_000), Join: costledger.JoinLogSpan,
			}},
			want: "Σ $10.00 · 1.0M in · 5.1K out · 1 tool",
		},
		{
			name:       "resumed, a background agent ran on after the main thread's last line: its calls are that launch's, nothing is flagged",
			claudeCost: 9.003,
			lines:      resumed("18:00:02.000", "9.003", "19:00:00.000"),
			extra: []costledger.Row{
				{
					RequestID:     "req_background",
					TS:            "2026-10-09T18:30:00.000Z",
					SessionID:     spendSession,
					AgentID:       "c1",
					QuerySource:   "agent:builtin:general-purpose",
					CostUSDMicros: micros(1_000_000),
					Join:          costledger.JoinLogSpan,
				},
			},
			want: "Σ $9.00 · 1.0M in · 5.1K out · 1 tool",
		},
		{
			name:   "a session older than its ledger whose launch could not log: the failure is named, not the gap",
			marker: "failed", claudeCost: 83.203, lines: resumed("17:00:00.000", "75.2011", "17:59:00.000"),
			want: "Σ $83.20 · 1.0M in · 5.1K out · 1 tool sink failed",
		},
		{
			name: "a ledger that cannot be read is named, claude code's total stands", noLedger: true, unreadable: true,
			claudeCost: 8.003, want: "Σ $8.00 · 1.0M in · 100 out · 1 tool ledger unreadable",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ledgerDir := t.TempDir()
			if tc.unreadable {
				must(t, os.Mkdir(filepath.Join(ledgerDir, spendSession+".jsonl"), 0o700))
			}
			if !tc.noLedger {
				writeSpendLedger(t, ledgerDir, append(spendRows(), tc.extra...))
			}
			marker := tc.marker
			switch marker {
			case "":
				marker = "on"
			case unmarked:
				marker = ""
			}
			child := tc.child
			if child == "" {
				child = spendChildResponse
			}
			data := input{SessionID: spendSession}
			data.Cost.TotalCostUSD = tc.claudeCost
			if !tc.noSession {
				data.TranscriptPath = spendTranscript(t, child, tc.lines...)
			}
			runtime := spendRuntime(t, t.TempDir(), ledgerDir)
			runtime.Env[claudelaunch.EnvCostLedger] = marker
			if tc.noPrices {
				runtime.Prices = nil
			}
			_, line := instrumentLine(runtime, data, "", time.Unix(1_790_000_000, 0))
			// the line up to its cache segment, the cache tests' subject
			head, _, _ := strings.Cut(stripANSICodes(line), " │ 💾")
			window := "   1.0M/? ctx unknown │ ⏳ 0s │ "
			if tc.noSession {
				window = "      ?/? ctx unknown │ ⏳ 0s │ "
			}
			wantText(t, "line", head, "🟢 ▱▱▱▱▱▱▱▱ ················ ?%"+window+tc.want)
		})
	}
}

// spendRuntime is a priced Claude render over the given cache and ledger directories.
func spendRuntime(t *testing.T, cacheDir, ledgerDir string) Runtime {
	t.Helper()
	return Runtime{
		Home: t.TempDir(), Engine: pfmengine.Claude, Prices: testPrices(t), CacheDir: cacheDir,
		Env: map[string]string{paths.EnvCostLedgerDir: ledgerDir},
	}
}

// The context gauge divides by the window Claude Code reports for the model
// it runs; an absent capacity remains unknown, never a model-family guess.
func TestContextWindowTakesTheHarnessSize(t *testing.T) {
	cases := []struct {
		name  string
		size  int64
		model string
		want  int64
	}{
		{name: "reported 200K on an opus", size: 200_000, model: "claude-opus-5-5", want: 200_000},
		{name: "reported 1M on a haiku", size: 1_000_000, model: "claude-haiku-5-5", want: 1_000_000},
		{name: "unreported haiku is unknown", model: "claude-haiku-5-5", want: 0},
		{name: "unreported opus is unknown", model: "claude-opus-5-5", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var data input
			data.ContextWindow.ContextWindowSize = tc.size
			data.Model.ID = tc.model
			if got := contextWindow(Runtime{Env: map[string]string{}}, data, transcript.Meta{}); got != tc.want {
				t.Fatalf("contextWindow = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestRenderContextLineReadsEachTranscriptOnce pins the read-once law for the
// main line: the gauge and the spend segment take their facts from one pass
// over the session transcript, and each sub-agent transcript is read once.
func TestRenderContextLineReadsEachTranscriptOnce(t *testing.T) {
	data := input{SessionID: spendSession}
	data.TranscriptPath = spendTranscript(t, spendChildResponse)
	runtime := spendRuntime(t, t.TempDir(), t.TempDir())
	counts := readCounter(t)
	_, line := instrumentLine(runtime, data, "", time.Unix(1_790_000_000, 0))
	if !strings.Contains(stripANSICodes(line), "Σ $8.00 · 1.0M in · 100 out · 1 tool") {
		t.Fatalf("line %q has no spend segment", line)
	}
	child := transcript.SubagentTranscript(strings.TrimSuffix(data.TranscriptPath, ".jsonl")+"/subagents", "c1")
	for _, path := range []string{data.TranscriptPath, child} {
		if got := counts()[path]; got != 1 {
			t.Errorf("%s read %d times in one render, want exactly 1", filepath.Base(path), got)
		}
	}
}

// TestRenderContextLineResumesFromItsCheckpoint pins the incremental read: a
// render after the session and a sub-agent grew by appending reads neither
// transcript whole again, and still renders the line a render with no
// checkpoint renders.
func TestRenderContextLineResumesFromItsCheckpoint(t *testing.T) {
	data := input{SessionID: spendSession}
	data.TranscriptPath = spendTranscript(t, spendChildResponse)
	child := transcript.SubagentTranscript(strings.TrimSuffix(data.TranscriptPath, ".jsonl")+"/subagents", "c1")
	render := func(cacheDir string) string {
		runtime := spendRuntime(t, cacheDir, t.TempDir()).normalized()
		_, line := instrumentLine(runtime, data, "", time.Unix(1_790_000_000, 0))
		return stripANSICodes(line)
	}
	cacheDir := t.TempDir()
	counts := readCounter(t)
	render(cacheDir)
	appendLine := func(path, line string) {
		file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = file.WriteString(line + "\n")
		must(t, err)
		must(t, file.Close())
	}
	appendLine(data.TranscriptPath, strings.ReplaceAll(spendMainResponse, `"m-1"`, `"m-2"`))
	appendLine(child, strings.NewReplacer(`"t1"`, `"t2"`, `"c-1"`, `"c-2"`).Replace(spendChildResponse))
	resumed := render(cacheDir)
	for _, path := range []string{data.TranscriptPath, child} {
		if got := counts()[path]; got != 1 {
			t.Errorf(
				"%s read whole %d times over two renders, want 1: the second must resume",
				filepath.Base(path),
				got,
			)
		}
	}
	if fresh := render(t.TempDir()); resumed != fresh {
		t.Errorf("resumed line %q, want the fresh read's %q", resumed, fresh)
	}
	if !strings.Contains(resumed, "Σ $16.01 · 2.0M in · ") {
		t.Errorf("resumed line %q, want both main responses and both child calls billed", resumed)
	}
}

// A subscription-backed gateway response has no provider dollar charge in the native ledger.
// Its published API-equivalent price must survive that ledger.
func TestGatewaySpendSurvivesNativeLedger(t *testing.T) {
	path := writeLines(t, filepath.Join(t.TempDir(), "session.jsonl"), gatewayResponse("gpt-6-sol-fast[1m]"))
	prices := testPrices(t)
	scanned, err := readTranscriptSpend(path, prices, transcriptScans{})
	must(t, err)
	gpt := func(micro int64) []costledger.Row {
		return []costledger.Row{{
			Model: "gpt-6-sol", CostUSDMicros: micros(micro), InputTokens: 100000,
			CacheReadTokens: 50000, OutputTokens: 10000,
		}}
	}
	for _, tc := range []struct {
		name string
		rows []costledger.Row
		want string
	}{
		{
			"native only",
			[]costledger.Row{{Model: "claude-sonnet-5-5", CostUSDMicros: micros(1000000), InputTokens: 100}},
			"Σ $1.31/150.1K/10.0K/0 API-eq",
		},
		{"zero gateway ledger", gpt(0), "Σ $0.31/150.0K/10.0K/0 API-eq"},
		{"already priced", gpt(310000), "Σ $0.31/150.0K/10.0K/0 API-eq"},
		{"no ledger", nil, "Σ $0.31/150.0K/10.0K/0 API-eq"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			books := ledgerBooks{ledger: costledger.Ledger{Present: tc.rows != nil, Rows: tc.rows}}
			spend := sessionSpendSegment(input{TranscriptPath: path}, prices, books, &scanned, transcriptScans{})
			wantText(t, "session", stripANSICodes(spend.text(spendSlash)), tc.want)
			if tc.rows != nil {
				child := scanned.withLedger(ledgerSpend(tc.rows))
				wantText(t, "subagent", stripANSICodes(spendFact(agentActivity{spend: child})),
					strings.Replace(tc.want, "Σ ", "Σ", 1))
			}
		})
	}
}

// gatewayResponse is a gateway model's finished response, $0.31 at gpt-6-sol's rates.
func gatewayResponse(model string) string {
	return `{"type":"assistant","message":{"id":"g","model":"` + model + `",` +
		`"usage":{"input_tokens":100000,"output_tokens":10000,"cache_read_input_tokens":50000}}}`
}

func TestGatewayStreamingEstimateIsNotBilled(t *testing.T) {
	scan := newSpendScan(testPrices(t))
	scan.line([]byte(`{"type":"assistant","message":{"id":"g","model":"gpt-6-sol",` +
		`"usage":{"input_tokens":900000,"output_tokens":0}}}`))
	spend := scan.total()
	if spend.usd != 0 || spend.in != 0 || !spend.partial {
		t.Fatalf("opening estimate billed as spend: %+v", spend)
	}
	got := stripANSICodes(spendFact(agentActivity{spend: spend}))
	wantText(t, "incomplete gateway must be explicit", got, "Σ$?/0/0/0 API-eq")
	scan.line([]byte(gatewayResponse("gpt-6-sol")))
	spend = scan.total()
	if spend.usd != 0.31 || spend.in != 150000 || spend.out != 10000 || spend.partial {
		t.Fatalf("final usage did not replace estimate: %+v", spend)
	}
}

// gatewayScan writes a one-response gateway transcript and reads its spend.
func gatewayScan(t *testing.T, line string) (string, agentSpend) {
	t.Helper()
	path := writeLines(t, filepath.Join(t.TempDir(), "session.jsonl"), line)
	spend, err := readTranscriptSpend(path, testPrices(t), transcriptScans{})
	must(t, err)
	return path, spend
}

func segmentText(t *testing.T, data input, books ledgerBooks, spend agentSpend) string {
	t.Helper()
	return stripANSICodes(sessionSpendSegment(data, testPrices(t), books, &spend, transcriptScans{}).text(spendSlash))
}

func nativeRow(ts string) costledger.Row {
	return costledger.Row{Model: "claude-sonnet-5-5", TS: ts, CostUSDMicros: micros(1000000)}
}

func TestGatewayRestoredTotalDoesNotCountTwice(t *testing.T) {
	path, spend := gatewayScan(t, gatewayResponse("gpt-6-sol"))
	spend.costStates = []costledger.CostState{{USD: 1.31}}
	books := ledgerBooks{ledger: costledger.Ledger{Present: true, Rows: []costledger.Row{nativeRow("")}}}
	wantText(t, "ambiguous restored gateway dollars stay a labeled floor",
		segmentText(t, input{TranscriptPath: path}, books, spend), "Σ $1.31+?/150.0K/10.0K/0 API-eq")
	data := input{TranscriptPath: path}
	data.Cost.TotalCostUSD = 0.01
	spend.costStates = nil
	wantText(t, "harness side-call keeps the gateway price",
		segmentText(t, data, ledgerBooks{}, spend), "Σ $0.31/150.0K/10.0K/0 API-eq")
}

func TestGatewayPostSnapshotSpendKeepsNativePreLedger(t *testing.T) {
	path, spend := gatewayScan(t, strings.Replace(gatewayResponse("gpt-6-sol"), `{"type":"assistant",`,
		`{"type":"assistant","timestamp":"2026-10-20T12:10:00Z",`, 1))
	at := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	spend.costStates = []costledger.CostState{{USD: 5, At: at, Until: at.Add(time.Minute)}}
	books := ledgerBooks{ledger: costledger.Ledger{Present: true, Rows: []costledger.Row{
		nativeRow("2026-10-20T12:05:00Z"),
		{Model: "gpt-6-sol", TS: "2026-10-20T12:10:00Z", CostUSDMicros: micros(0)},
	}}}
	data := input{TranscriptPath: path}
	data.Cost.TotalCostUSD = 6
	wantText(t, "new gateway call adds to known native history",
		segmentText(t, data, books, spend), "Σ $6.31/150.0K/10.0K/0 pre-ledger API-eq")
}
