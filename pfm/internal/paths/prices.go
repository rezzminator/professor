package paths

import "path/filepath"

// PricesStatePath is the price table the last refresh fetched, kept beside its
// stamp in the per-user state directory, so a refresh never writes inside the
// Professor clone and a binary-only install keeps its refresh too.
func PricesStatePath(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "prices.json")
}

// PricesStampPath is the record of the last price check that confirmed the
// refreshed price table at PricesStatePath.
func PricesStampPath(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "prices-checked")
}
