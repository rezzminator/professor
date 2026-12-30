package tokens

import (
	"strings"
	"testing"
)

func TestOMPReportPricesEveryCallOnce(t *testing.T) {
	root := t.TempDir()
	seedOMPUsage(t, root)
	code, stdout, stderr := auditWith(t, Options{OMPRoots: []string{root}}, "--omp", "--project", "/work/garden",
		"--prices", fixture(t, "model-cost.json"))
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	gaps, table, found := strings.Cut(stdout, "\n\nSTARTED")
	if !found {
		t.Fatalf("no table in %q", stdout)
	}
	for _, want := range []string{
		"5 sessions of 6", "1 malformed lines", "1 synthetic/zero-usage calls", `2 UNPRICED calls {"acme/moon-1":2}`,
		"1 sessions older than the window", "1 sessions outside --project /work/garden",
		"1 calls a fork repeats from the session it was made from — counted once, there",
	} {
		if !strings.Contains(gaps, want) {
			t.Errorf("head %q does not say %q", gaps, want)
		}
	}
	const want = `          SESSION       MODEL        LABEL                           IN      CACHED        OUT   EST USD   OMP USD
2026-09-21 04:00 chat-one      claude-sonne main                     2,100,000           0    100,000     $6.30     $7.25
2026-09-21 04:02 child         gpt-5.6-sol  subagent (scout)           200,000     100,000     10,000     $0.64     $0.00
2026-09-21 04:09 partly        claude-sonne main                       200,090           0         10    $0.40+     $0.30
2026-09-21 04:05 fork-one      claude-sonne main                        10,000           0          0     $0.02     $0.50
2026-09-21 04:07 unpriced      moon-1       main                           900           0        100       n/a     $0.75

TOTAL 2,621,100 tok · uncached in 1,410,990 · cache write 1,000,000 · cached in 100,000 · out 110,110 (incl. 35 reasoning) · $7.36+
SIDE CALLS 2 of 7 calls are omp's own (model_usage: titles, recaps, compactions): $0.20+ of the total
OMP USD is omp's own recorded cost, shown beside EST USD and never in its place: $8.80 in all
2 session(s) made calls on an unpriced model: "n/a" when every call was, a "+" when only some were — their TOKENS are in the total, their DOLLARS are not.
`
	if table != want {
		t.Errorf("table:\n%s\nwant:\n%s", table, want)
	}
}
