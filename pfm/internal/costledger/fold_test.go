package costledger

import (
	"slices"
	"testing"
)

// half is one request-less row as the sink writes it: a log half carries the cost and agent "?",
// a span half the agent and no cost. stamp is a time of 2026-11-01.
func half(join, stamp, agent, model string, in, out int64, cost *int64, spanID string) Row {
	return Row{
		TS: "2026-11-01T" + stamp + "Z", SessionID: sessionA, AgentID: agent, QuerySource: "agent_summary",
		Model: model, InputTokens: in, OutputTokens: out, CacheReadTokens: 300, CacheCreationTokens: 40,
		CostUSDMicros: cost, Speed: "normal", Effort: "high", Join: join,
		TraceID: "7a87346f49bf253d079d966a1e591680", SpanID: spanID,
	}
}

// totals is what n rows of half's cache counts add up to.
func totals(micros int64, unknown, n int, in, out int64) Totals {
	return Totals{
		Micros: micros, UnknownCost: unknown, Rows: n, InputTokens: in, OutputTokens: out,
		CacheReadTokens: 300 * int64(n), CacheCreationTokens: 40 * int64(n),
	}
}

// Each request-less call the sink wrote twice, a log half and a span half, reads as one row: the log
// half's cost, the span half's agent, its tokens once. A half with no partner reads as it is.
func TestReadFoldsTheTwoHalvesOfARequestlessCall(t *testing.T) {
	const span, other = "af5ff631c56f3db94", "a05a97f21afaf0c6d"
	with := func(r Row, edit func(*Row)) Row { edit(&r); return r }
	stamped := func(r Row, stamp, spanID string) Row {
		return with(r, func(r *Row) { r.TS, r.SpanID = "2026-11-01T"+stamp+"Z", spanID })
	}
	logHalf := half(JoinLog, "05:14:48.841", UnknownAgent, "claude-opus-5-5", 10, 2, micros(40), "3bf5c6d39d319461")
	spanHalf := half(JoinSpan, "05:14:48.840", span, "claude-opus-5-5[1m]", 10, 2, nil, "81196dc5ba4e3c35")
	spanHalf.TraceID = "2e26ff246250f68367dda115c44ee9f5"
	spanAlone := half(JoinSpan, "05:15:18.807", other, "claude-opus-5-5", 7, 5, nil, "4c73ad4109de2aaa")
	logAlone := half(JoinLog, "05:15:48.000", UnknownAgent, "claude-opus-5-5", 3, 9, micros(60), "08348527ca9691dc")
	type kept struct {
		agent, join string
		cost        int64 // -1: null
	}
	paired := []kept{{span, JoinLogSpan, 40}}
	for _, tc := range []struct {
		name  string
		rows  []Row
		kept  []kept
		total Totals
	}{
		{"a log half and its span half are one priced call of the span's agent", []Row{logHalf, spanHalf}, paired, totals(40, 0, 1, 10, 2)},
		{"a span half alone is an unknown cost", []Row{spanAlone}, []kept{{other, JoinSpan, -1}}, totals(0, 1, 1, 7, 5)},
		{"a log half alone counts as it is", []Row{logAlone}, []kept{{UnknownAgent, JoinLog, 60}}, totals(60, 0, 1, 3, 9)},
		{
			"a pair, a span alone and a log alone: the pair at its first half's place",
			[]Row{logHalf, spanAlone, spanHalf, logAlone},
			[]kept{{span, JoinLogSpan, 40}, {other, JoinSpan, -1}, {UnknownAgent, JoinLog, 60}},
			totals(100, 1, 3, 20, 16),
		},
		{
			"halves a second apart still pair",
			[]Row{stamped(logHalf, "05:14:49.840", logHalf.SpanID), spanHalf},
			paired, totals(40, 0, 1, 10, 2),
		},
		{
			"halves more than a second apart are two calls",
			[]Row{stamped(logHalf, "05:14:49.841", logHalf.SpanID), spanHalf},
			[]kept{{UnknownAgent, JoinLog, 40}, {span, JoinSpan, -1}},
			totals(40, 1, 2, 20, 4),
		},
		{
			"two alike calls pair by the nearest stamps, the main thread's span naming no agent",
			[]Row{
				logHalf, stamped(logHalf, "05:14:49.341", "1bf5c6d39d319461"),
				stamped(with(spanHalf, func(r *Row) { r.AgentID = "" }), "05:14:49.340", "df3977383deb1bcb"), spanHalf,
			},
			[]kept{{span, JoinLogSpan, 40}, {"", JoinLogSpan, 40}},
			totals(80, 0, 2, 20, 4),
		},
		{
			"a log that lost its span and an alike span that lost its log read as one priced call",
			[]Row{logHalf, stamped(with(spanHalf, func(r *Row) { r.AgentID = other }), "05:14:49.841", "df3977383deb1bcb")},
			[]kept{{other, JoinLogSpan, 40}},
			totals(40, 0, 1, 10, 2),
		},
		{
			"halves of different token counts are two calls",
			[]Row{logHalf, with(spanHalf, func(r *Row) { r.OutputTokens = 3 })},
			[]kept{{UnknownAgent, JoinLog, 40}, {span, JoinSpan, -1}},
			totals(40, 1, 2, 20, 5),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			appendAll(t, dir, tc.rows...)
			ledger := ledgerOf(t, dir)
			var got []kept
			for _, r := range ledger.Rows {
				cost := int64(-1)
				if r.CostUSDMicros != nil {
					cost = *r.CostUSDMicros
				}
				got = append(got, kept{r.AgentID, r.Join, cost})
			}
			if !slices.Equal(got, tc.kept) || ledger.Faults != 0 {
				t.Fatalf("rows = %v faults %d, want %v", got, ledger.Faults, tc.kept)
			}
			if total := Sum(ledger.Rows); total != tc.total {
				t.Fatalf("Sum = %+v, want %+v", total, tc.total)
			}
		})
	}
}
