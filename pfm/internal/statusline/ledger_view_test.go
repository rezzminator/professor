package statusline

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An agent's spend is its own rows and every agent's below it, the tree drawn by the rows'
// parent_agent_id and by the meta files, a cycle ending, an unattributed row ("?") never taken
// for a child, an agent with no row yet reported as none.
func TestLedgerViewSpendWalksTheLedgerAndMetaEdges(t *testing.T) {
	rows := []costledger.Row{
		ledgerRow("r1", "top", "", 1_000_000),
		ledgerRow("r2", "ledger-child", "top", 20_000),
		ledgerRow("r3", "ledger-grandchild", "ledger-child", 300),
		ledgerRow("r4", "meta-child", "", 4),
		ledgerRow("r5", costledger.UnknownAgent, "top", 50_000_000),
		ledgerRow("r6", "", "", 600_000_000),
	}
	view := newLedgerView(rows)
	meta := map[string][]string{"top": {"meta-child"}, "meta-child": {"top"}}
	cases := []struct {
		name   string
		id     string
		meta   map[string][]string
		micros int64
		rows   int
		known  bool
	}{
		{name: "ledger edges at any depth", id: "top", micros: 1_020_300, rows: 3, known: true},
		{name: "a child alone", id: "ledger-child", micros: 20_300, rows: 2, known: true},
		{
			name:   "meta edges join the ledger's, a cycle ends",
			id:     "top",
			meta:   meta,
			micros: 1_020_304,
			rows:   4,
			known:  true,
		},
		{name: "an agent with no row yet", id: "unwritten", known: false},
	}
	for _, tc := range cases {
		spend, ok := view.spend(tc.id, tc.meta)
		if ok != tc.known {
			t.Fatalf("%s: known = %v, want %v", tc.name, ok, tc.known)
		}
		if !ok {
			continue
		}
		wantIn := int64(tc.rows) * (10 + 100 + 1000)
		if math.Abs(spend.usd-float64(tc.micros)/1e6) > 1e-12 || spend.in != wantIn || spend.out != int64(tc.rows)*5 ||
			!spend.fromLedger || spend.partial {
			t.Errorf(
				"%s: spend = %+v, want $%v over %d rows (in %d)",
				tc.name,
				spend,
				float64(tc.micros)/1e6,
				tc.rows,
				wantIn,
			)
		}
	}
}

// The ledger total is the main thread's own rows plus every top-level agent with everything below
// it: nothing is counted twice and nothing is left out.
func TestLedgerSpendsAddUpToTheSessionTotal(t *testing.T) {
	ledgerDir := useLedgerSample(t)
	ledger, err := costledger.ForSession(ledgerDir, ledgerSampleSession)
	if err != nil || len(ledger.Rows) != 15 {
		t.Fatalf("sample ledger = %d rows, %v; want 15", len(ledger.Rows), err)
	}
	view := newLedgerView(ledger.Rows)
	nested := map[string]bool{}
	for _, children := range view.Children {
		for _, child := range children {
			nested[child] = true
		}
	}
	own := view.ByAgent[""]
	rest := own.spend()
	roots := 0
	for agent := range view.ByAgent {
		if agent == "" || nested[agent] {
			continue
		}
		roots++
		below, ok := view.spend(agent, nil)
		if !ok {
			t.Fatalf("top-level agent %s has rows but no spend", agent)
		}
		rest.usd += below.usd
		rest.in += below.in
		rest.out += below.out
	}
	all := ledgerSpend(ledger.Rows)
	if roots != 1 || math.Abs(rest.usd-all.usd) > 1e-12 || rest.in != all.in || rest.out != all.out {
		t.Fatalf("main + %d top-level = $%v/%d/%d, ledger total $%v/%d/%d", roots, rest.usd, rest.in, rest.out,
			all.usd, all.in, all.out)
	}
}

// The kept view answers only for the ledger it was made from: a row appended, a
// file replaced under the same size or an unreadable keep is read anew.
func TestLedgerViewIsKeptOnlyWhileTheLedgerStandsUnchanged(t *testing.T) {
	const session = "sess-kept"
	root := t.TempDir()
	dir, scans := filepath.Join(root, "ledger"), filepath.Join(root, "scans")
	for _, made := range []string{dir, scans} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	path, err := costledger.Path(dir, session)
	if err != nil {
		t.Fatal(err)
	}
	line := func(id, agent string, cost int64) string {
		row := ledgerRow(id, agent, "", cost)
		row.SessionID, row.Model = session, "gpt-5.5"
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded) + "\n"
	}
	var warned strings.Builder
	runtime := Runtime{
		Home: root, Env: map[string]string{paths.EnvCostLedgerDir: dir}, Warn: &warned,
		scans: transcriptScans{dir: scans, warn: &warned},
	}
	micros := func() int64 {
		t.Helper()
		view := loadLedgerView(runtime, session)
		if view == nil {
			return -1
		}
		fresh := runtime
		fresh.scans.dir = ""
		if whole := loadLedgerView(fresh, session); !reflect.DeepEqual(view, whole) {
			t.Errorf("kept view %+v, a whole read's %+v", view, whole)
		}
		spend, _ := view.spend("a", nil)
		return int64(math.Round(spend.usd * 1e6))
	}
	keptFile := func() string {
		t.Helper()
		entries, err := os.ReadDir(scans)
		if err != nil || len(entries) != 1 {
			t.Fatalf("kept views %v, %v; want one", entries, err)
		}
		return filepath.Join(scans, entries[0].Name())
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := micros(); got != -1 {
		t.Fatalf("no ledger: $%d, want none", got)
	}
	write(path, line("r1", "a", 11))
	if got := micros(); got != 11 {
		t.Fatalf("first read: %d micros, want 11", got)
	}
	kept, err := os.ReadFile(keptFile())
	if err != nil {
		t.Fatal(err)
	}
	// A view of the same ledger that says otherwise proves the kept one answers.
	write(keptFile(), strings.Replace(string(kept), `"Micros":11`, `"Micros":12`, 1))
	if view := loadLedgerView(runtime, session); view.ByAgent["a"].Total.Micros != 12 {
		t.Fatalf("unchanged ledger: %+v, want the kept view", view.ByAgent["a"])
	}
	write(path, line("r1", "a", 11)+line("r2", "a", 5))
	if got := micros(); got != 16 {
		t.Fatalf("a row appended: %d micros, want 16", got)
	}
	replaced := filepath.Join(root, "replaced")
	write(replaced, line("r1", "a", 11)+line("r2", "a", 7))
	if err := os.Rename(replaced, path); err != nil {
		t.Fatal(err)
	}
	if got := micros(); got != 18 {
		t.Fatalf("the ledger replaced: %d micros, want 18", got)
	}
	if err := os.MkdirAll(costledger.ObservationsDir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(costledger.ObservationsDir(dir), session+".jsonl"), line("r3", "a", 2))
	if got := micros(); got != 20 {
		t.Fatalf("an observation added: %d micros, want 20", got)
	}
	if warned.Len() != 0 {
		t.Fatalf("warned %q", warned.String())
	}
	write(keptFile(), "")
	if got := micros(); got != 20 || warned.Len() != 0 {
		t.Fatalf(
			"an empty keep, as a power cut leaves it: %d micros, warned %q; want 20 and silence",
			got,
			warned.String(),
		)
	}
	write(keptFile(), "{")
	if got := micros(); got != 20 ||
		warned.String() != "statusline: agents: kept ledger view "+keptFile()+" (reading the ledger): unexpected end of JSON input\n" {
		t.Fatalf("a torn keep: %d micros, warned %q; want 20 and the keep named", got, warned.String())
	}
}
