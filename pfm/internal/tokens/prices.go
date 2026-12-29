package tokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/pricing/modelcost"
)

// priceBook is the one price table a run reads, loaded once before any
// transcript: a saved table (--prices) or the table `pfm model-cost` serves.
type priceBook struct {
	table      pricing.Table
	saved      string // the --prices path; "" for the served table
	servedFrom *string
	refresh    *pricing.RefreshReport
	override   *pricing.Override
	billing    *pricing.Billing
	// overrideFailure is why the served table's override did not load: the
	// run is then priced by the published table without it.
	overrideFailure string
	// tableFailure is why no published table loaded: the run then prices
	// nothing, every dollar "n/a", every token still counted.
	tableFailure string
}

// loadSaved reads a saved `pfm model-cost --json --all` document, or a bare
// prices.json table.
func loadSaved(path string) (*priceBook, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("--prices %s: %w", path, err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(content, &probe); err != nil {
		return nil, fmt.Errorf("--prices %s: %w", path, err)
	}
	if _, isDocument := probe["served_from"]; !isDocument {
		table, err := pricing.DecodeTable(content, path)
		if err != nil {
			return nil, fmt.Errorf("--prices %s: %w", path, err)
		}
		return &priceBook{table: table, saved: path}, nil
	}
	doc, err := pricing.DecodeDocument(content, path)
	if err != nil {
		return nil, fmt.Errorf("--prices %s: %w", path, err)
	}
	if doc.Model != "" {
		return nil, fmt.Errorf(
			"--prices %s: a single-model lookup (%s); prices come from `pfm model-cost --json --all`",
			path,
			doc.Model,
		)
	}
	book := bookOf(doc)
	book.saved = path
	return book, nil
}

// refreshPrices is modelcost.Refresh, the seam a test swaps to serve a table
// that cannot be loaded.
var refreshPrices = modelcost.Refresh

// loadServed refreshes and serves the table exactly as `pfm model-cost` does.
// An invalid override leaves the published table: the audit still counts
// every token, priced without the override, the failure named in its data gaps.
// A published table that cannot be loaded leaves an empty book: every dollar
// "n/a", every token counted, the failure named in the data gaps.
func loadServed(ctx context.Context, options modelcost.Options) (*priceBook, error) {
	prices, result, err := refreshPrices(ctx, options)
	var override *pricing.OverrideError
	if err != nil && !errors.As(err, &override) {
		return &priceBook{tableFailure: fmt.Sprintf("load the price table: %v", err)}, nil
	}
	book := bookOf(modelcost.PriceDocument(prices, result, "", prices.Rows))
	if override != nil {
		book.overrideFailure = err.Error()
	}
	return book, nil
}

func bookOf(doc pricing.Document) *priceBook {
	served, refresh := doc.ServedFrom, doc.Refresh
	return &priceBook{
		table:      doc.Table(),
		servedFrom: &served,
		refresh:    &refresh,
		override:   doc.Override,
		billing:    doc.Billing,
	}
}

// catalog is the pricing provenance the report and its JSON carry.
func (book *priceBook) catalog() *object {
	sources := make([]*object, len(book.table.Sources))
	for i, source := range book.table.Sources {
		sources[i] = newObject().set("provider", source.Provider).set("url", source.URL)
	}
	out := newObject()
	if book.saved != "" {
		out.set("saved", book.saved)
	} else {
		out.set("saved", nil)
	}
	out.set("fetched_at", book.table.FetchedAt).set("sources", sources)
	if book.tableFailure != "" {
		out.set("table_failure", book.tableFailure)
	}
	if book.billing != nil {
		out.set("billing", newObject().set("route", book.billing.Route).set("region", book.billing.Region).
			set("configured", book.billing.Configured).set("multiplier", book.billing.Multiplier))
	} else {
		out.set("billing", nil)
	}
	if book.servedFrom != nil {
		out.set("served_from", *book.servedFrom)
	} else {
		out.set("served_from", nil)
	}
	if book.refresh == nil {
		return out.set("refresh", nil)
	}
	return out.set("refresh", refreshObject(*book.refresh))
}

// refreshObject is the refresh report in the member order pfm writes it,
// each optional member present only when pfm writes it.
func refreshObject(report pricing.RefreshReport) *object {
	out := newObject().set("status", report.Status)
	if report.Error != "" {
		out.set("error", report.Error)
	}
	if report.Changed != nil {
		out.set("changed", *report.Changed)
	}
	if report.Persisted != nil {
		out.set("persisted", *report.Persisted)
	}
	if report.PersistError != "" {
		out.set("persist_error", report.PersistError)
	}
	if report.StampError != "" {
		out.set("stamp_error", report.StampError)
	}
	return out
}

// rates are a model's rates at a call's context; found is false for a model
// no row prices.
func (book *priceBook) rates(model string, window float64) (pricing.Row, pricing.Rates, bool) {
	row, found := book.table.Resolve(model)
	if !found {
		return pricing.Row{}, pricing.Rates{}, false
	}
	return row, row.RatesAt(int64(window)), true
}

// readRate is the row's cache-read rate: hit on a Claude row, cached on a Codex one.
func readRate(row pricing.Row, rates pricing.Rates) *float64 {
	if row.Engine == pricing.EngineCodex {
		return rates.Cached
	}
	return rates.Hit
}

// microsDollars is a ledger amount as the report's $ column writes it; a cost
// under a cent is named, never rendered $0.00.
func microsDollars(micros int64) string {
	switch {
	case micros < 0:
		return "-" + microsDollars(-micros)
	case micros > 0 && micros < 5000:
		return "<$0.01"
	}
	return dollars(float64(micros) / 1e6)
}

func countWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func addTotals(left, right costledger.Totals) costledger.Totals {
	return costledger.Totals{
		Micros:      left.Micros + right.Micros,
		UnknownCost: left.UnknownCost + right.UnknownCost,
		Rows:        left.Rows + right.Rows,
	}
}

// sourceLine is one row of the per-query_source split.
type sourceLine struct {
	source  string
	micros  int64
	rows    int
	unknown int
}

// sourceLines is the per-query_source split, dearest first.
func sourceLines(rows []costledger.Row) []sourceLine {
	var lines []sourceLine
	at := map[string]int{}
	for index := range rows {
		source := firstText(rows[index].QuerySource, noModel)
		i, seen := at[source]
		if !seen {
			i = len(lines)
			at[source] = i
			lines = append(lines, sourceLine{source: source})
		}
		sum := costledger.Sum(rows[index : index+1])
		lines[i].micros += sum.Micros
		lines[i].rows += sum.Rows
		lines[i].unknown += sum.UnknownCost
	}
	stableSort(lines, func(left, right sourceLine) float64 { return float64(right.micros - left.micros) })
	return lines
}
