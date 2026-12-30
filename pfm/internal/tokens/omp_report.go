package tokens

import (
	"cmp"
	"strings"
)

// ompCash is an estimate over calls: "n/a" when none was priced, a "+" when only some were.
func ompCash(usd float64, calls, unpriced int) string {
	switch unpriced {
	case 0:
		return "$" + fixed(usd, 2)
	case calls:
		return notPriced
	}
	return "$" + fixed(usd, 2) + "+"
}

func (a *auditor) printOMP(rows []ompRow, sessions int) {
	var total ompRow
	partly := 0
	for k := range rows {
		row := &rows[k]
		total.in += row.in
		total.read += row.read
		total.write += row.write
		total.out += row.out
		total.reasoning += row.reasoning
		total.cost += row.cost
		total.recorded += row.recorded
		total.calls += row.calls
		total.unpriced += row.unpriced
		total.side += row.side
		total.sideUnpriced += row.sideUnpriced
		total.sideCost += row.sideCost
		if row.unpriced != 0 {
			partly++
		}
	}
	count := func(value int64) string { return grouped(float64(value)) }
	a.print("TOKEN AUDIT · omp · last " + num(a.hours) + "h · " + strings.Join(a.ompRoots, ", ") + " · " +
		num(float64(len(rows))) + " sessions of " + num(float64(sessions)))
	a.print(a.gapsLine())
	a.print("\n" + padEnd("STARTED", 17) + padEnd("SESSION", 14) + padEnd("MODEL", 13) + padEnd("LABEL", 22) +
		padStart("IN", 12) + padStart("CACHED", 12) + padStart("OUT", 11) + padStart("EST USD", 10) +
		padStart("OMP USD", 10))
	for k := range firstN(rows, a.opts.top) {
		row := &rows[k]
		a.print(padEnd(strings.Replace(utf16Slice(isoTime(row.at), 0, 16), "T", " ", 1), 17) +
			padEnd(utf16Tail(row.id, 12), 14) + padEnd(utf16Slice(cmp.Or(row.model, "?"), 0, 12), 13) +
			padEnd(utf16Slice(row.label, 0, 21), 22) + padStart(count(row.in+row.read+row.write), 12) +
			padStart(count(row.read), 12) + padStart(count(row.out), 11) +
			padStart(ompCash(row.cost, row.calls, row.unpriced), 10) + padStart("$"+fixed(row.recorded, 2), 10))
	}
	if len(rows) > a.opts.top {
		a.print("  … " + num(float64(len(rows)-a.opts.top)) + " further sessions folded into the total below")
	}
	a.print("\nTOTAL " + count(total.in+total.read+total.write+total.out) + " tok · uncached in " + count(total.in) +
		" · cache write " + count(total.write) + " · cached in " + count(total.read) + " · out " +
		count(total.out) + " (incl. " + count(total.reasoning) + " reasoning) · " +
		ompCash(total.cost, total.calls, total.unpriced))
	a.print("SIDE CALLS " + num(float64(total.side)) + " of " + num(float64(total.calls)) + " calls are omp's own " +
		"(model_usage: titles, recaps, compactions): " + ompCash(total.sideCost, total.side, total.sideUnpriced) +
		" of the total")
	a.print("OMP USD is omp's own recorded cost, shown beside EST USD and never in its place: $" +
		fixed(total.recorded, 2) + " in all")
	if partly != 0 {
		a.print(num(float64(partly)) + " session(s) made calls on an unpriced model: " +
			`"n/a" when every call was, a "+" when only some were ` +
			"— their TOKENS are in the total, their DOLLARS are not.")
	}
}
