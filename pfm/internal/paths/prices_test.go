package paths

import "testing"

func TestPricesStateFilesSitInThePfmStateDirectory(t *testing.T) {
	for _, row := range []struct {
		name, got, want string
	}{
		{"state file", PricesStatePath("/h"), "/h/.local/state/pfm/prices.json"},
		{"stamp", PricesStampPath("/h"), "/h/.local/state/pfm/prices-checked"},
	} {
		if row.got != row.want {
			t.Errorf("%s = %q, want %q", row.name, row.got, row.want)
		}
	}
}
