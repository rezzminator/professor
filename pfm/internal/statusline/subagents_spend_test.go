package statusline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/tokens"
)

// Claude Code streams one response as several lines; a line with no message
// id still names its request, and one request is one response, billed once.
// The last streamed line is the complete one, but a keyed line that reports
// zero for every counter (Claude Code re-appends the last reply that way
// after a compaction) never replaces a response already counted.
func TestReadTranscriptSpendBillsAResponseOncePerRequestID(t *testing.T) {
	line := func(request, id, usage string) string {
		if request != "" {
			request = `"requestId":"` + request + `",`
		}
		if id != "" {
			id = `"id":"` + id + `",`
		}
		return `{"type":"assistant",` + request + `"message":{` + id + `"model":"claude-opus-5-5","usage":{` + usage + `}}}`
	}
	const (
		zeroed = `"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0`
		early  = `"input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":3`
		// The shape Claude Code writes: the counters zeroed, the cache_creation
		// breakdown left as the real reply had it.
		written  = `"input_tokens":2,"cache_read_input_tokens":134001,"cache_creation_input_tokens":1073,"output_tokens":588,"cache_creation":{"ephemeral_1h_input_tokens":1073,"ephemeral_5m_input_tokens":0}`
		replayed = `"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0,"cache_creation":{"ephemeral_1h_input_tokens":1073,"ephemeral_5m_input_tokens":0}`
		final    = `"input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":7`
	)
	for _, row := range []struct {
		name    string
		lines   []string
		in, out int64
		usd     float64
	}{
		{"request id repeated", []string{line("req_1", "", final), line("req_1", "", final)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"later streamed record overwrites", []string{line("", "msg_x", early), line("", "msg_x", final)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"zeroed replay of a message id", []string{line("", "msg_x", final), line("", "msg_x", zeroed)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"zeroed replay of a request id", []string{line("req_1", "", final), line("req_1", "", zeroed)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"zeroed replay keeping its cache breakdown", []string{line("", "msg_x", written), line("", "msg_x", replayed)}, 135076, 588, (2*4.0 + 588*20.0 + 134001*0.2 + 1073*8.0) / 1e6},
		{"zeroed first record of a new id", []string{line("", "msg_x", zeroed)}, 0, 0, 0},
		{"zeroed record of another id adds nothing", []string{line("", "msg_x", final), line("", "msg_y", zeroed)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"zeroed record with no id counts on its own", []string{line("", "", final), line("", "", zeroed)}, 1100, 7, (100*4.0 + 7*20.0 + 1000*0.2) / 1e6},
		{"output only record replaces the early one", []string{line("", "msg_x", early), line("", "msg_x", `"output_tokens":7`)}, 0, 7, 7 * 20.0 / 1e6},
	} {
		t.Run(row.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent-x.jsonl")
			if err := os.WriteFile(path, []byte(strings.Join(row.lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatalf("write transcript: %v", err)
			}
			spend, err := readTranscriptSpend(path, testPrices(t), transcriptScans{})
			if err != nil {
				t.Fatalf("readTranscriptSpend: %v", err)
			}
			if spend.in != row.in || spend.out != row.out || math.Abs(spend.usd-row.usd) > 1e-12 {
				t.Fatalf(
					"spend in/out/usd = %d/%d/%v, want %d/%d/%v",
					spend.in,
					spend.out,
					spend.usd,
					row.in,
					row.out,
					row.usd,
				)
			}
		})
	}
}

// A row's spend is the agent's own billing plus every agent's below it, at
// any depth; a floor it cannot vouch for says "+?", never a quiet low number.
func TestAgentFactsSpendCoversTheWholeTree(t *testing.T) {
	const (
		// $3000e-6 on sonnet-5-5: 1000 in at $2, 100 out at $10.
		childResponse = `{"type":"assistant","message":{"id":"c-1","model":"claude-sonnet-5-5",` +
			`"usage":{"input_tokens":1000,"output_tokens":100}}}`
		// $8 on opus-5-5: one million tokens written to the 1-hour cache at $8.
		grandchildResponse = `{"type":"assistant","message":{"id":"g-1","model":"claude-opus-5-5","usage":` +
			`{"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}}}}`
		unpricedResponse = `{"type":"assistant","message":{"id":"u-1","model":"claude-nonesuch-9",` +
			`"usage":{"input_tokens":500,"output_tokens":50}}}`
	)
	cases := []struct {
		name        string
		transcripts map[string][]string
		parents     map[string]string
		tornMeta    []string // agents whose meta file is overwritten with a torn one
		want        string   // what follows the gauge, ANSI stripped
		warn        string
	}{
		{
			name:        "a lone agent: its own two responses, the repeated one once",
			transcripts: map[string][]string{"p": agentTranscriptLines},
			parents:     map[string]string{"p": ""},
			want:        "Σ$0.01/2.0K/35/2│Opus 5.5│1 error│💾94%│⟲1",
		},
		{
			name: "a streamed response counts its last line, the final output",
			transcripts: map[string][]string{"p": agentTranscriptLines, "c1": {
				`{"type":"assistant","message":{"id":"s-1","model":"claude-sonnet-5-5","usage":{"input_tokens":1000,"output_tokens":8}}}`,
				`{"type":"assistant","message":{"id":"s-1","model":"claude-sonnet-5-5","usage":{"input_tokens":1000,"output_tokens":100}}}`,
				turnEnded,
			}},
			parents: map[string]string{"p": "", "c1": "p"},
			want:    "0/1│Σ$0.01/3.0K/135/2│Opus 5.5│1 error│💾94%│⟲1",
		},
		{
			name: "a child and a grandchild add in",
			transcripts: map[string][]string{
				"p": agentTranscriptLines, "c1": {childResponse, turnEnded}, "g1": {grandchildResponse, turnEnded},
			},
			parents: map[string]string{"p": "", "c1": "p", "g1": "c1"},
			want:    "0/2│Σ$8.01/1.0M/135/2│Opus 5.5│1 error│💾94%│⟲1",
		},
		{
			name:        "a model the table cannot price leaves a floor",
			transcripts: map[string][]string{"p": agentTranscriptLines, "c1": {unpricedResponse, turnEnded}},
			parents:     map[string]string{"p": "", "c1": "p"},
			want:        "0/1│Σ$0.01/2.5K/85/2+?│Opus 5.5│1 error│💾94%│⟲1",
		},
		{
			name:        "a child transcript that cannot be read leaves a floor and its cause",
			transcripts: map[string][]string{"p": agentTranscriptLines},
			parents:     map[string]string{"p": "", "c1": "p"},
			want:        "0/1│Σ$0.01/2.0K/35/2+?│Opus 5.5│1 error│💾94%│⟲1",
			warn:        "statusline: agents: p: nested agents: open sub-agent transcript {dir}/session/subagents/agent-c1.jsonl: open {dir}/session/subagents/agent-c1.jsonl: no such file or directory\n",
		},
		{
			name: "an agent whose meta file cannot be read leaves the nested sum a floor, the readable child still adds in",
			transcripts: map[string][]string{
				"p": agentTranscriptLines, "c1": {unpricedResponse, turnEnded}, "c2": {childResponse, turnEnded},
			},
			parents:  map[string]string{"p": "", "c1": "p", "c2": "p"},
			tornMeta: []string{"c1"},
			want:     "0/1 (1 unread)│Σ$0.01/3.0K/135/2+?│Opus 5.5│1 error│💾94%│⟲1",
			warn:     "statusline: agents: p: nested agents: parse sub-agent meta {dir}/session/subagents/agent-c1.meta.json: unexpected end of JSON input\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			session := nestedSession(t, tc.transcripts, tc.parents)
			for _, id := range tc.tornMeta {
				dir := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents")
				if err := os.WriteFile(
					filepath.Join(dir, "agent-"+id+".meta.json"),
					[]byte(`{"agentTy`),
					0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			got, warned := factsOfOne(t, session, parentTask)
			if got != tc.want {
				t.Errorf("content = %q, want %q", got, tc.want)
			}
			if got := strings.ReplaceAll(warned, filepath.Dir(session), "{dir}"); got != tc.warn {
				t.Errorf("warn = %q, want %q", got, tc.warn)
			}
		})
	}
}

// With no price table every row still counts its tokens; the dollars say "$?".
func TestAgentFactsSpendWithoutPrices(t *testing.T) {
	session := nestedSession(t, map[string][]string{"p": agentTranscriptLines}, map[string]string{"p": ""})
	rows, _ := factLinesFixture(t, agentsFixture{session: session, noPrices: true}, parentTask)
	if content := rows["p"]; content != "Σ$?/2.0K/35/2│Opus 5.5│1 error│💾94%│⟲1" {
		t.Fatalf("facts = %q, want the tokens counted and the dollars $?", content)
	}
}

// The statusline's spend and `pfm tokens` price one transcript through the one
// pricing package: the same table yields the same dollars on both surfaces.
func TestSpendAgreesWithPfmTokens(t *testing.T) {
	pricesPath, err := filepath.Abs(filepath.Join("..", "tokens", "testdata", "fixtures", "model-cost.json"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(pricesPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := pricing.DecodeDocument(content, pricesPath)
	if err != nil {
		t.Fatal(err)
	}
	prices := &pricing.Prices{Table: doc.Table()}
	line := func(id, model string, input, output, read, write5m, write1h int) string {
		return `{"type":"assistant","timestamp":"2026-09-21T05:00:00Z","cwd":"/w/demo","sessionId":"s1",` +
			`"requestId":"req_` + id + `","message":{"id":"` + id + `","model":"` + model + `",` +
			`"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":` + strconv.Itoa(input) +
			`,"output_tokens":` + strconv.Itoa(output) + `,"cache_read_input_tokens":` + strconv.Itoa(read) +
			`,"cache_creation_input_tokens":` + strconv.Itoa(write5m+write1h) + `,"cache_creation":{"ephemeral_5m_input_tokens":` +
			strconv.Itoa(write5m) + `,"ephemeral_1h_input_tokens":` + strconv.Itoa(write1h) + `}}}}`
	}
	root := filepath.Join(t.TempDir(), "projects")
	path := filepath.Join(root, "-w-demo", "s1.jsonl")
	lines := []string{
		line("m1", "claude-sonnet-5", 1000, 100, 2000, 400, 0),
		line("m2", "claude-sonnet-5", 30, 250, 3400, 600, 200),
		line("m2", "claude-sonnet-5", 30, 250, 3400, 600, 200),
		line("m3", "claude-opus-5-5", 12, 900, 4000, 0, 1500),
		// a gpt model through the gpt-gateway: Anthropic-shaped usage, priced at its Codex row on both surfaces
		line("m4", "gpt-5.6-sol", 1000, 100, 2000, 400, 0),
		// a response that consulted the advisor: priced at the advisor's model on both surfaces
		strings.Replace(strings.Replace(advisorResponse("claude-opus-5-5"), `{"type":"assistant",`,
			`{"type":"assistant","timestamp":"2026-09-21T05:00:00Z","cwd":"/w/demo","sessionId":"s1",`, 1),
			"claude-sonnet-5-5", "claude-sonnet-5", 1),
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spend, err := readTranscriptSpend(path, prices, transcriptScans{})
	if err != nil || spend.partial || spend.priced != 6 || spend.advisorUSD == 0 {
		t.Fatalf("statusline spend = %+v, %v; want five priced responses and one priced advisor", spend, err)
	}

	out := filepath.Join(t.TempDir(), "audit.json")
	var stdout, stderr bytes.Buffer
	code := tokens.Audit(context.Background(), tokens.Options{
		Args: []string{"--prices", pricesPath, "--out", out}, Stdout: &stdout, Stderr: &stderr,
		Clock: clock.NewFake(time.Date(2026, 9, 21, 6, 0, 0, 0, time.UTC)), Env: &paths.MapEnv{HostnameValue: "h"},
		Location: time.UTC, ClaudeRoots: []string{root},
	})
	if code != 0 {
		t.Fatalf("pfm tokens exit %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var audit struct {
		USD     map[string]float64 `json:"usd"`
		Calls   int                `json:"calls"`
		Advisor struct {
			USD float64 `json:"usd"`
		} `json:"advisor"`
	}
	if err := json.Unmarshal(data, &audit); err != nil {
		t.Fatal(err)
	}
	total := 0.0
	for _, usd := range audit.USD {
		total += usd
	}
	if audit.Calls != 5 || math.Abs(total-spend.usd) > 1e-12 || total == 0 ||
		math.Abs(audit.Advisor.USD-spend.advisorUSD) > 1e-12 {
		t.Errorf("pfm tokens $%v (advisor $%v) over %d calls, statusline $%v (advisor $%v); want one price",
			total, audit.Advisor.USD, audit.Calls, spend.usd, spend.advisorUSD)
	}
}

// advisorResponse is a Sonnet response that consulted the Opus advisor once,
// as the harness records it: the top level is the executor's two message
// iterations, the advisor iteration is billed to the advisor model beside them.
func advisorResponse(advisorModel string) string {
	model := ""
	if advisorModel != "" {
		model = `,"model":"` + advisorModel + `"`
	}
	return `{"type":"assistant","requestId":"req_a1","message":{"id":"a1","model":"claude-sonnet-5-5","usage":` +
		`{"input_tokens":4,"cache_creation_input_tokens":1442,"cache_read_input_tokens":175106,"output_tokens":1240,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":552,"ephemeral_1h_input_tokens":0},"iterations":[` +
		`{"input_tokens":2,"output_tokens":26,"cache_read_input_tokens":87277,"cache_creation_input_tokens":552,"type":"message"},` +
		`{"input_tokens":177,"output_tokens":1422,"cache_read_input_tokens":0,"cache_creation_input_tokens":89334,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":89334,"ephemeral_1h_input_tokens":0},"type":"advisor_message"` + model + `},` +
		`{"input_tokens":2,"output_tokens":1214,"cache_read_input_tokens":87829,"cache_creation_input_tokens":890,"type":"message"}]}}}`
}

// An advisor consultation is priced at the advisor's own model and counted in
// the agent's spend, apart from the executor's own dollars.
func TestReadTranscriptSpendPricesTheAdvisorAtItsOwnModel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-x.jsonl")
	if err := os.WriteFile(path, []byte(advisorResponse("claude-opus-5-5")+"\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	spend, err := readTranscriptSpend(path, testPrices(t), transcriptScans{})
	if err != nil {
		t.Fatalf("readTranscriptSpend: %v", err)
	}
	executor := (4*2.0 + 1240*10.0 + 175106*0.2 + 1442*2.5) / 1e6
	advisor := (177*4.0 + 1422*20.0 + 89334*5.0) / 1e6
	if math.Abs(spend.advisorUSD-advisor) > 1e-12 || math.Abs(spend.usd-(executor+advisor)) > 1e-12 {
		t.Errorf(
			"usd %v advisor %v; want %v = executor %v + advisor %v",
			spend.usd,
			spend.advisorUSD,
			executor+advisor,
			executor,
			advisor,
		)
	}
	if spend.in != 4+1442+175106+177+89334 || spend.out != 1240+1422 || spend.partial {
		t.Errorf(
			"in/out %d/%d partial %v; want the advisor's tokens counted with the executor's",
			spend.in,
			spend.out,
			spend.partial,
		)
	}
	got := spendFact(agentActivity{spend: agentSpend{usd: 1.5, advisorUSD: 0.25, priced: 1}})
	if got != "Σ$1.50/0/0/0 adv $0.25" {
		t.Errorf("segment %q; want the advisor's dollars shown as advisor spend", got)
	}
	if got := spendFact(agentActivity{spend: agentSpend{usd: 1.5, priced: 1}}); got != "Σ$1.50/0/0/0" {
		t.Errorf("segment %q; want no advisor mark without advisor spend", got)
	}
}

// An advisor model the table cannot price leaves the sum a floor, never a
// quiet low number, and the executor's own dollars are still counted.
func TestReadTranscriptSpendMarksAnUnpricedAdvisorAsAFloor(t *testing.T) {
	for _, model := range []string{"claude-nonesuch-9", ""} {
		path := filepath.Join(t.TempDir(), "agent-x.jsonl")
		if err := os.WriteFile(path, []byte(advisorResponse(model)+"\n"), 0o600); err != nil {
			t.Fatalf("write transcript: %v", err)
		}
		spend, err := readTranscriptSpend(path, testPrices(t), transcriptScans{})
		if err != nil {
			t.Fatalf("readTranscriptSpend: %v", err)
		}
		executor := (4*2.0 + 1240*10.0 + 175106*0.2 + 1442*2.5) / 1e6
		if !spend.partial || spend.advisorUSD != 0 || math.Abs(spend.usd-executor) > 1e-12 {
			t.Errorf("advisor model %q: %+v; want a partial sum of the executor's %v", model, spend, executor)
		}
		if got := stripANSICodes(spendFact(agentActivity{spend: spend})); !strings.Contains(got, " adv n/a") ||
			strings.Contains(got, "adv $") {
			t.Errorf("advisor model %q: segment %q; want the advisor's dollars as n/a, never $0", model, got)
		}
	}
}

// An iteration type pfm does not know may have billed what the top level does
// not carry: the sum is a floor, never a quiet total.
func TestReadTranscriptSpendMarksAnUnknownIterationAsAFloor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-x.jsonl")
	line := `{"type":"assistant","requestId":"req_f1","message":{"id":"f1","model":"claude-sonnet-5-5","usage":` +
		`{"input_tokens":1000,"output_tokens":100,"iterations":[` +
		`{"input_tokens":900,"output_tokens":40,"type":"message","model":"claude-fable-5-1"},` +
		`{"input_tokens":1000,"output_tokens":100,"type":"fallback_message","model":"claude-sonnet-5-5"}]}}}`
	if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
	spend, err := readTranscriptSpend(path, testPrices(t), transcriptScans{})
	if err != nil {
		t.Fatalf("readTranscriptSpend: %v", err)
	}
	if !spend.partial || spend.priced != 1 || math.Abs(spend.usd-(1000*2.0+100*10.0)/1e6) > 1e-12 {
		t.Errorf("%+v; want the top level priced and the sum a floor", spend)
	}
}

const (
	// ledgerSampleSession is the session of costledger's sample-15.jsonl: 15 rows, $1.2941 — the
	// main thread $0.340251 and the top-level agent a..02 with its children a..01 and a..03
	// $0.953849 (a..02 alone $0.787435, a..01 $0.078574, a..03 $0.08784).
	ledgerSampleSession = "00000000-0000-4000-8000-0000000000a1"
	ledgerAgentRoot     = "a0000000000000002"
	ledgerAgentFirst    = "a0000000000000001"
	ledgerAgentSecond   = "a0000000000000003"
)

// useLedgerSample copies the sample ledger into a fresh ledger directory and returns it; a render
// reaches it only through the env ledgerEnv builds.
func useLedgerSample(t *testing.T) string {
	t.Helper()
	sample, err := os.ReadFile(filepath.Join("..", "costledger", "testdata", "sample-15.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ledgerSampleSession+".jsonl"), sample, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func ledgerTask(id string) string {
	return `{"id":"` + id + `","status":"running","startTime":1790244000000,` +
		`"model":"claude-opus-5-5","contextWindowSize":1000000}`
}

// ledgerFactLines reads the tasks of one session under the ledger in ledgerDir and returns each
// agent's factLine.
func ledgerFactLines(t *testing.T, ledgerDir, sessionID, session string, ids ...string) map[string]string {
	t.Helper()
	tasks := make([]string, 0, len(ids))
	for _, id := range ids {
		tasks = append(tasks, ledgerTask(id))
	}
	lines, _ := factLinesFixture(
		t,
		agentsFixture{session: session, sessionID: sessionID, env: ledgerEnv(ledgerDir)},
		tasks...)
	return lines
}

// With a ledger a row's dollars and tokens are the ledger rows of that agent and every agent below
// it, side calls included, the tree taken from the rows' parent_agent_id (agent a..03 has no meta
// file at all) and the meta files. The main line's one dollar amount is the ledger total, and it is
// the main thread's own rows plus every top-level row.
func TestAgentFactsPricesRowsFromTheLedger(t *testing.T) {
	ledgerDir := useLedgerSample(t)
	session := nestedSession(t,
		map[string][]string{ledgerAgentRoot: agentTranscriptLines, ledgerAgentFirst: agentTranscriptLines},
		map[string]string{ledgerAgentRoot: "", ledgerAgentFirst: ledgerAgentRoot})
	rows := ledgerFactLines(
		t,
		ledgerDir,
		ledgerSampleSession,
		session,
		ledgerAgentRoot,
		ledgerAgentFirst,
		ledgerAgentSecond,
	)
	for id, want := range map[string]string{
		ledgerAgentRoot:   "1/1│Σ$0.95/740.0K/3.2K/4│Opus 5.5│1 error│💾94%│⟲1",
		ledgerAgentFirst:  "Σ$0.08/224.3K/1.3K/2│Opus 5.5│1 error│💾94%│⟲1",
		ledgerAgentSecond: "Σ$0.09/224.5K/1.4K/?│Opus 5.5│💾!", // no transcript: its context is unknown
	} {
		if rows[id] != want {
			t.Errorf("row %s = %q, want %q", id, rows[id], want)
		}
	}

	var mainRows float64
	ledger, err := costledger.ForSession(ledgerDir, ledgerSampleSession)
	if err != nil || len(ledger.Rows) != 15 {
		t.Fatalf("sample ledger = %d rows, %v; want 15", len(ledger.Rows), err)
	}
	for _, row := range ledger.Rows {
		if row.AgentID == "" {
			mainRows += float64(*row.CostUSDMicros) / 1e6
		}
	}
	data := input{SessionID: ledgerSampleSession}
	runtime := Runtime{
		Home:   t.TempDir(),
		Engine: pfmengine.Claude,
		Prices: testPrices(t),
		Env: map[string]string{
			paths.EnvCostLedgerDir:     ledgerDir,
			claudelaunch.EnvCostLedger: "on",
		},
	}
	// the main line's total is the main rows plus the top-level row
	_, line := instrumentLine(runtime, data, "", subagentNow)
	if got, want := fmt.Sprintf(
		"main rows $%.4f: %s",
		mainRows,
		stripANSICodes(line),
	), "main rows $0.3403: 🟢 ▱▱▱▱▱▱▱▱ ················ ?%      ?/? ctx unknown │ ⏳ 0s │ Σ $1.29 · 1.0M in · 4.0K out · ? tools"; got != want {
		t.Errorf("main line = %q, want %q", got, want)
	}
}

// An agent the ledger has no row for yet (its calls reach the ledger up to 20 s late) keeps today's
// transcript pricing; an advisor consulted by a ledger-priced agent stays its own "adv $X".
func TestAgentFactsLedgerRowFallsBackAndKeepsTheAdvisor(t *testing.T) {
	dir := useLedgerSample(t)
	if err := costledger.Append(dir, costledger.Row{
		RequestID: "req_adv", TS: "2026-10-09T18:40:00.000Z", SessionID: ledgerSampleSession, AgentID: "adv1",
		QuerySource: "agent:builtin:general-purpose", Model: "claude-sonnet-5-5", InputTokens: 10, OutputTokens: 20,
		CostUSDMicros: micros(1_000_000), Join: costledger.JoinLogSpan,
	}); err != nil {
		t.Fatal(err)
	}
	session := nestedSession(t,
		map[string][]string{"fresh": agentTranscriptLines, "adv1": {advisorResponse("claude-opus-5-5")}},
		map[string]string{"fresh": "", "adv1": ""})
	rows := ledgerFactLines(t, dir, ledgerSampleSession, session, "fresh", "adv1")
	if want := "Σ$0.01/2.0K/35/2"; rows["fresh"] != "Σ$0.01/2.0K/35/2│Opus 5.5│1 error│💾94%│⟲1" {
		t.Errorf("row without ledger rows = %q, want transcript pricing %q", rows["fresh"], want)
	}
	// the gauge reads the transcript's call, not the payload's 1.0K:
	// its last executor iteration (2 + 87829 + 890), never the top level's sum of both
	if want := "Σ$1.00/10/20/0 adv $0.48"; rows["adv1"] != "Σ$1.00/10/20/0 adv $0.48│Sonnet 5.5│💾99%" {
		t.Errorf("ledger-priced row = %q, want %q", rows["adv1"], want)
	}
}

// A sub-agent whose ledger rows all lack a cost (a span-only join) keeps its transcript's price,
// tokens and tool calls: the ledger prices nothing of it, so it must not overwrite them with $0.00.
func TestAgentFactsLedgerRowsWithoutCostKeepTheTranscriptPrice(t *testing.T) {
	dir := useLedgerSample(t)
	if err := costledger.Append(dir, costledger.Row{
		RequestID: "req_null", TS: "2026-10-09T18:40:00.000Z", SessionID: ledgerSampleSession, AgentID: "fresh",
		Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 20, Join: costledger.JoinSpan,
	}); err != nil {
		t.Fatal(err)
	}
	session := nestedSession(t, map[string][]string{"fresh": agentTranscriptLines}, map[string]string{"fresh": ""})
	got := ledgerFactLines(t, dir, ledgerSampleSession, session, "fresh")["fresh"]
	if want := "Σ$0.01/2.0K/35/2│Opus 5.5│1 error│💾94%│⟲1"; got != want {
		t.Errorf("row whose ledger rows carry no cost = %q, want %q", got, want)
	}
}

// A sub-agent whose transcript did not read and whose ledger rows all lack a cost keeps the
// ledger's tokens with unknown dollars: neither a manufactured $0.00 nor a row of "?".
func TestAgentFactsCostlessLedgerRowsStandInForAnUnreadTranscript(t *testing.T) {
	dir := useLedgerSample(t)
	if err := costledger.Append(dir, costledger.Row{
		RequestID: "req_ghost", TS: "2026-10-09T18:40:00.000Z", SessionID: ledgerSampleSession, AgentID: "ghost",
		Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 20, Join: costledger.JoinSpan,
	}); err != nil {
		t.Fatal(err)
	}
	session := nestedSession(t, map[string][]string{"fresh": agentTranscriptLines}, map[string]string{"fresh": ""})
	got := ledgerFactLines(t, dir, ledgerSampleSession, session, "ghost")["ghost"]
	if want := "Σ$?/10/20/?"; got != "Σ$?/10/20/?│Opus 5.5│💾!" {
		t.Errorf("row with costless ledger rows and no transcript = %q, want %q", got, want)
	}
}

// A sub-agent that ran through the gpt-gateway's chatgpt route leaves a
// Claude Code transcript whose usage the gateway wrote Anthropic-shaped
// (input_tokens = total - cached - written): the row prices it at its Codex
// row's rates, input and a cache write at in, cache read at cached, output at
// out (the tiers are pricing's TestResponseRequestsCostParts).
func TestAgentFactsSpendPricesAGatewayGptAtItsCodexRow(t *testing.T) {
	gpt := func(usage string) []string {
		return []string{
			`{"type":"assistant","message":{"id":"g-1","model":"gpt-6-sol","usage":` + usage + `}}`, turnEnded,
		}
	}
	const task = `{"id":"p","status":"completed","startTime":1790244000000,` +
		`"model":"gpt-6-sol","contextWindowSize":1000000,"label":"orchestrate"}`
	for _, tc := range []struct {
		name  string
		lines []string
		want  string // the row, ANSI stripped
	}{
		{
			// 100K+10K at $2, 150K read at $0.2, 1M out at $10: 0.22 + 0.03 + 10.
			name: "the base tier, a cache write billed as input",
			lines: gpt(`{"input_tokens":100000,"output_tokens":1000000,"cache_read_input_tokens":150000,` +
				`"cache_creation_input_tokens":10000}`),
			want: "Σ$10.25/260.0K/1.0M/0 API-eq│sol-6│💾∅ 57%",
		},
		{
			name: "a model no row prices stays unpriced",
			lines: []string{
				`{"type":"assistant","message":{"id":"g-1","model":"gpt-nonesuch-9","usage":` +
					`{"input_tokens":1000,"output_tokens":100,"cache_read_input_tokens":0}}}`, turnEnded,
			},
			want: "Σ$?/1.0K/100/0 API-eq│9-nonesuch│💾∅ 0%",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := nestedSession(t, map[string][]string{"p": tc.lines}, map[string]string{"p": ""})
			// the row is read inside the minute after the turn ended, before a finished row collapses
			got, _ := factsOfOneAt(t, session, task, subagentStart.Add(90*time.Second))
			// the transcript's call leads the payload's 1K; the catalog this test never
			// writes leaves the gpt window unknown
			if got != tc.want {
				t.Errorf("content = %q, want %q", got, tc.want)
			}
		})
	}
}

// ledgerEnv is the closed environment whose cost ledger directory is dir.
func ledgerEnv(dir string) map[string]string {
	return map[string]string{paths.EnvCostLedgerDir: dir}
}

// Agents resolves the ledger from the env it is handed, never the process's: a decoy
// ledger in the process environment (the real one a test must not reach) is not read, the injected
// one is. The same ledger is read by the main line through its Runtime, so the totals add up.
func TestAgentFactsReadsTheLedgerUnderTheInjectedEnv(t *testing.T) {
	decoy := t.TempDir()
	t.Setenv(paths.EnvCostLedgerDir, decoy)
	ledgerDir := useLedgerSample(t)
	session := nestedSession(t,
		map[string][]string{ledgerAgentRoot: agentTranscriptLines},
		map[string]string{ledgerAgentRoot: ""})
	rows := ledgerFactLines(t, ledgerDir, ledgerSampleSession, session, ledgerAgentRoot)
	if want := "$0.95/740.0K/3.2K/"; rows[ledgerAgentRoot] != "Σ$0.95/740.0K/3.2K/2│Opus 5.5│1 error│💾94%│⟲1" {
		t.Fatalf("row = %q, want the injected ledger's %q", rows[ledgerAgentRoot], want)
	}
}

func TestRenderGatewayZeroLedgerWithNativeChild(t *testing.T) {
	const final = `{"type":"assistant","message":{"id":"g","model":"gpt-6-sol","usage":{"input_tokens":100000,"output_tokens":10000,"cache_read_input_tokens":50000}}}`
	session := nestedSession(
		t,
		map[string][]string{"p": {final}, "c": {spendChildResponse}},
		map[string]string{"p": "", "c": "p"},
	)
	dir := t.TempDir()
	writeSpendLedger(t, dir, []costledger.Row{
		{
			RequestID:       "g",
			SessionID:       spendSession,
			AgentID:         "p",
			Model:           "gpt-6-sol",
			InputTokens:     100000,
			CacheReadTokens: 50000,
			OutputTokens:    10000,
			CostUSDMicros:   micros(0),
		},
		{
			RequestID:     "c",
			SessionID:     spendSession,
			AgentID:       "c",
			ParentAgentID: "p",
			Model:         "claude-sonnet-5-5",
			InputTokens:   1000,
			OutputTokens:  100,
			CostUSDMicros: micros(3000),
		},
	})
	rows := ledgerFactLines(t, dir, spendSession, session, "p", "c")
	if rows["p"] != "1/1│Σ$0.31/151.0K/10.1K/1 API-eq│sol-6│💾∅ 33%" {
		t.Fatalf("gateway parent lost price/native child: %q", rows["p"])
	}
	if rows["c"] != "Σ$0.00/1.0K/100/1│Sonnet 5.5│💾–" {
		t.Fatalf("native child changed: %q", rows["c"])
	}
}

// The main line's total needs no parent map: an agent whose meta file cannot be
// read is still in the subagents directory, and its transcript's spend counts.
func TestSessionSpendCountsAgentsWhoseMetaCannotBeRead(t *testing.T) {
	const response = `{"type":"assistant","message":{"id":"%s","model":"claude-sonnet-5-5",` +
		`"usage":{"input_tokens":1000,"output_tokens":100}}}`
	session := nestedSession(t, map[string][]string{"c1": {fmt.Sprintf(response, "c-1")}}, map[string]string{"c1": ""})
	if err := os.WriteFile(session, []byte(fmt.Sprintf(response, "m-1")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(strings.TrimSuffix(session, ".jsonl"), "subagents", "agent-c1.meta.json")
	if err := os.WriteFile(meta, []byte(`{"agentTy`), 0o600); err != nil {
		t.Fatal(err)
	}
	spend, err := sessionSpend(session, testPrices(t), nil, transcriptScans{})
	if err != nil {
		t.Fatal(err)
	}
	if spend.in != 2000 || spend.out != 200 || spend.priced != 2 || spend.partial {
		t.Fatalf("spend = %s, want both transcripts' 2000 in and 200 out, priced, no floor", spendView(spend))
	}
}

// A failed read keeps what it folded as a floor; one that never opened, or
// folded nothing, keeps nothing.
func TestFailedReadSpendKeepsOnlyWhatWasFolded(t *testing.T) {
	folded := agentSpend{in: 1000, out: 100, priced: 1, tools: 2}
	for _, tc := range []struct {
		name   string
		folded agentSpend
		opened bool
		want   agentSpend
	}{
		{"read failed after folding", folded, true, agentSpend{in: 1000, out: 100, priced: 1, tools: 2, partial: true, behind: true}},
		{"read failed before folding", agentSpend{}, true, agentSpend{}},
		{"never opened", folded, false, agentSpend{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := failedReadSpend(
				tc.folded,
				tc.opened,
			); spendView(got) != spendView(tc.want) ||
				got.behind != tc.want.behind {
				t.Fatalf(
					"failedReadSpend = %s behind=%v, want %s behind=%v",
					spendView(got),
					got.behind,
					spendView(tc.want),
					tc.want.behind,
				)
			}
		})
	}
}

// spendFact is the spend segment of the factLine the door's facts of an agent
// read as activity give.
func spendFact(activity agentActivity) string {
	activity.cacheHit = -1
	return strings.Split(factLine(newAgentFacts(subagentTask{}, &activity, 0)), "│")[0]
}
