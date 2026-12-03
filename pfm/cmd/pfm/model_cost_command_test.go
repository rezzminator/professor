package main

import (
	"bytes"
	"regexp"
	"testing"
)

func TestModelCostCLIEntry(t *testing.T) {
	jailTest(t)
	// The jail sets PFM_PRICES_OFFLINE=1: the dispatch reaches the refresh, which fetches nothing and reports why.
	var out, errs bytes.Buffer
	code := run([]string{"model-cost", "--check"}, &out, &errs)
	// The row count and fetch time belong to the embedded table, not to this dispatch; the jail's home holds no
	// refreshed table, so the embedded one serves.
	got := regexp.MustCompile(`\d+ rows · fetched \S+ · from embedded`).
		ReplaceAllString(out.String(), "{n} rows · fetched {t} · from embedded")
	if want := "prices: {n} rows · fetched {t} · from embedded · refresh offline · billing: direct/global (default; cloud rates may differ) · override: none\n"; code != 0 ||
		got != want {
		t.Fatalf("model-cost --check code=%d stderr=%q stdout = %q, want %q", code, errs.String(), got, want)
	}
}
