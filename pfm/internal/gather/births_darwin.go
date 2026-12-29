//go:build darwin

package gather

// macOS gives its pids out in no order that tells the newest, so every look needs the whole table.
func newestPID(string) (int, error) { return 0, nil }

type pidEntries struct{}

func (*pidEntries) between(int, int) ([]int, bool, error) { return nil, false, nil }
