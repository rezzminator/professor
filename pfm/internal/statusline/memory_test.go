package statusline

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

func appendText(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestMemoryRendersWhatAFirstRenderWould walks one chat through every change
// its files can take between two renders of a worker: the render that remembers
// draws the line a render that remembers nothing draws, and reads whole only a
// file it has not read (whole: transcripts it read from the top).
func TestMemoryRendersWhatAFirstRenderWould(t *testing.T) {
	main := spendTranscript(t, spendChildResponse)
	agents := transcript.SubagentsDir(main)
	child := transcript.SubagentTranscript(agents, "c1")
	ledgerDir, cache := t.TempDir(), t.TempDir()
	prices := testPrices(t)
	data := input{SessionID: spendSession, TranscriptPath: main}
	call := func(id string) string { return strings.ReplaceAll(spendMainResponse, `"m-1"`, `"`+id+`"`) + "\n" }
	childCall := func(id string) string {
		return strings.NewReplacer(`"t1"`, `"t-`+id+`"`, `"c-1"`, `"`+id+`"`).Replace(spendChildResponse) + "\n"
	}
	settle := func(at time.Time) {
		t.Helper()
		if err := os.Chtimes(agents, at, at); err != nil {
			t.Fatal(err)
		}
	}
	addAgent := func(id string) {
		t.Helper()
		path := transcript.SubagentTranscript(agents, id)
		appendText(t, path, childCall(id))
		appendText(t, transcript.SubagentMetaPath(path), `{"agentType":"rr-pro"}`)
	}
	// spares stand in for c3's two files, so that a file system whose folders
	// grow with their entries (tmpfs) shows c3 no better than one whose do not.
	spares := func(change func(path string)) {
		c3 := transcript.SubagentTranscript(agents, "c3")
		for _, path := range []string{c3, transcript.SubagentMetaPath(c3)} {
			change(filepath.Join(agents, "x"+filepath.Base(path)[1:]))
		}
	}
	settle(time.Now().Add(-time.Hour))
	tick := time.Now()
	memory := new(Memory)
	render := func(memory *Memory, cache string) string {
		runtime := Runtime{
			Home: t.TempDir(), Engine: pfmengine.Claude, Prices: prices, CacheDir: cache, Memory: memory,
			Env: map[string]string{paths.EnvCostLedgerDir: ledgerDir},
		}.normalized()
		_, line := instrumentLine(runtime, data, "", time.Unix(1_790_000_000, 0))
		return stripANSICodes(line)
	}
	for _, step := range []struct {
		name   string
		change func()
		want   string
		whole  int
	}{
		{"first render", func() {}, "Σ $8.00 · 1.0M in · 100 out · 1 tool", 2},
		{"nothing changed", func() {}, "Σ $8.00 · 1.0M in · 100 out · 1 tool", 0},
		{"a reply landed", func() { appendText(t, main, call("m-2")) }, "Σ $16.00 · 2.0M in · 100 out · 1 tool", 0},
		{
			"a reply cut mid-write", func() { appendText(t, main, call("m-3")[:60]) },
			"Σ $16.00 · 2.0M in · 100 out · 1 tool", 0,
		},
		{
			"the cut reply completed", func() { appendText(t, main, call("m-3")[60:]) },
			"Σ $24.00 · 3.0M in · 100 out · 1 tool", 0,
		},
		{"a sub-agent's reply landed", func() { appendText(t, child, childCall("c-2")) }, "Σ $24.01 · 3.0M in · 200 out · 2 tools", 0},
		{"a sub-agent started", func() { addAgent("c2") }, "Σ $24.01 · 3.0M in · 300 out · 3 tools", 1},
		{"the listing held in one clock tick", func() {
			spares(func(path string) { appendText(t, path, "") })
			settle(tick)
		}, "Σ $24.01 · 3.0M in · 300 out · 3 tools", 0},
		{"a sub-agent started in that tick", func() {
			spares(func(path string) {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			})
			addAgent("c3")
			settle(tick)
		}, "Σ $24.01 · 3.0M in · 400 out · 4 tools", 1},
		// Settled, so what follows is drawn with nothing read anew but its own change.
		{"the listing settled", func() { settle(time.Now().Add(-time.Hour)) }, "Σ $24.01 · 3.0M in · 400 out · 4 tools", 0},
		{"no price table", func() { prices = nil }, "Σ $?", 0},
		{"the price table back", func() { prices = testPrices(t) }, "Σ $24.01 · 3.0M in · 400 out · 4 tools", 0},
		{
			"the transcript replaced", func() {
				appendText(t, main+".new", call("m-1"))
				if err := os.Rename(main+".new", main); err != nil {
					t.Fatal(err)
				}
			}, "Σ $8.01 · 1.0M in · 400 out · 4 tools", 1,
		},
		{"Claude Code's total moved", func() { data.Cost.TotalCostUSD = 8.5 }, "Σ $8.50 · 1.0M in · 400 out · 4 tools unlogged", 0},
		{"a ledger began", func() {
			data.Cost.TotalCostUSD = 0
			writeSpendLedger(t, ledgerDir, spendRows())
		}, "Σ $8.00 · 1.0M in · 5.1K out · 4 tools", 0},
		{"a call reached the ledger", func() {
			row := spendRows()[0]
			row.RequestID, row.CostUSDMicros = "req_late", micros(1_000_000)
			writeSpendLedger(t, ledgerDir, []costledger.Row{row})
		}, "Σ $9.00 · 2.0M in · 10.1K out · 4 tools", 0},
		{"the ledger pruned", func() {
			if err := os.Remove(filepath.Join(ledgerDir, spendSession+".jsonl")); err != nil {
				t.Fatal(err)
			}
		}, "Σ $8.01 · 1.0M in · 400 out · 4 tools", 0},
		{"a sub-agent's transcript gone", func() {
			if err := os.Remove(child); err != nil {
				t.Fatal(err)
			}
		}, "Σ $8.01+? · 1.0M in · 200 out · 2 tools", 0},
		// A reply with no id is counted by its line, so a line folded twice shows.
		{
			"a reply without an id, its newline not yet written",
			func() { appendText(t, main, strings.TrimSuffix(call(""), "\n")) },
			"Σ $16.01+? · 2.0M in · 200 out · 2 tools", 0,
		},
		// The state held the cut line, so no read resumes from it.
		{"its newline written", func() { appendText(t, main, "\n") }, "Σ $16.01+? · 2.0M in · 200 out · 2 tools", 1},
	} {
		step.change()
		whole := 0
		restore := transcript.ObserveWholeReads(func(path string) {
			if strings.HasPrefix(path, strings.TrimSuffix(main, ".jsonl")) {
				whole++
			}
		})
		got := render(memory, cache)
		restore()
		if fresh := render(nil, t.TempDir()); got != fresh || !strings.Contains(got, step.want) {
			t.Fatalf("%s: line %q\nwant the first render's %q\nholding %q", step.name, got, fresh, step.want)
		}
		if whole != step.whole {
			t.Fatalf("%s: %d transcripts read from the top, want %d", step.name, whole, step.whole)
		}
	}
}

// A worker's checkpoint lags its memory: the worker that follows it folds the
// lines in between and draws the same line, reading nothing from the top.
func TestMemoryLeavesTheNextWorkerACheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	scans := newTranscriptScans(filepath.Join(t.TempDir(), "cache"), &strings.Builder{})
	scans.deadline = time.Time{}
	kind := foldKinds[0]
	scans.memory = new(Memory)
	state := kind.fold(t)
	scans.memory.holdFold(kind.kind, path, state)
	for index, line := range scanFixtureLines {
		appendText(t, path, line+"\n")
		if done, err := scans.fold(path, kind.kind, state); err != nil || !done {
			t.Fatalf("fold after line %d: done %v, %v", index, done, err)
		}
	}
	full := fullView(t, kind.kind, kind.fold, kind.view, path)
	if got := kind.view(state); got != full {
		t.Fatalf("held fold %s, want the full read's %s", got, full)
	}
	next := scans
	next.memory = nil
	if got, done, whole := foldCounting(t, next, path); got != full || !done || whole != 0 {
		t.Fatalf("next worker's fold %s done %v whole reads %d, want %s, true, 0", got, done, whole, full)
	}
}

// The served price table is held until the override beside the config, or the
// refreshed table, changes.
func TestMemoryServesAnEditedPriceOverride(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "pfm.config.json")
	memory := new(Memory)
	var stderr bytes.Buffer
	in := func(prices *pricing.Prices) float64 {
		t.Helper()
		row, ok := prices.Resolve("claude-lab-1")
		if !ok {
			return -1
		}
		parts, _ := row.ClaudeCostParts(pricing.ClaudeUsage{Input: 1_000_000})
		return parts.Total()
	}
	first := memory.servedPrices(home, config, &stderr, "test")
	if again := memory.servedPrices(home, config, &stderr, "test"); again != first || in(first) != -1 {
		t.Fatalf("an unchanged table was read again, or prices claude-lab-1 at %v", in(first))
	}
	for _, edit := range []struct {
		usd  string
		want float64
	}{{"3", 3}, {"7", 7}} {
		body := `{"version":2,"rows":[{"key":"claude-lab-1","engine":"claude","in":` + edit.usd +
			`,"out":10,"hit":0.2,"w5m":2.5,"w1h":4}]}`
		scratch := config + ".tmp"
		if err := os.WriteFile(scratch, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(scratch, pfmconfig.PricesPath(config)); err != nil {
			t.Fatal(err)
		}
		if got := in(memory.servedPrices(home, config, &stderr, "test")); got != edit.want {
			t.Fatalf("override at $%s: 1M tokens cost %v, want %v; stderr %q", edit.usd, got, edit.want, &stderr)
		}
	}
}

// The held spend segment stands only while everything it is computed from does.
func TestMemorySegmentFollowsWhatItIsComputedFrom(t *testing.T) {
	memory := &Memory{changes: 1}
	prices, other := &pricing.Prices{}, &pricing.Prices{}
	computed := 0
	for _, step := range []struct {
		name     string
		changes  uint64
		prices   *pricing.Prices
		total    float64
		readable bool
		marker   string
		computed int
	}{
		{"first", 1, prices, 1, true, "", 1},
		{"nothing changed", 1, prices, 1, true, "", 1},
		{"something read anew", 2, prices, 1, true, "", 2},
		{"another price table", 2, other, 1, true, "", 3},
		{"the total moved", 2, other, 2, true, "", 4},
		{"the spend unreadable", 2, other, 2, false, "", 5},
		{"readable again", 2, other, 2, true, "", 6},
		{"a marker", 2, other, 2, true, "unlogged", 7},
	} {
		memory.changes = step.changes
		got := memory.spendSegment(step.prices, step.total, step.readable, step.marker, func() spendText {
			computed++
			return spendText{toolsKnown: step.readable}
		})
		if computed != step.computed || got.toolsKnown != step.readable {
			t.Errorf("%s: computed %d times, tools known %t; want %d and %t",
				step.name, computed, got.toolsKnown, step.computed, step.readable)
		}
	}
}
