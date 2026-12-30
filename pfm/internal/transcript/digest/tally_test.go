package digest

import (
	"slices"
	"testing"
)

func TestTallyOrdersByCountThenFirstSeen(t *testing.T) {
	counter := newTally()
	for _, key := range []string{"Read", "Bash", "Bash", "Grep", "Read", "Bash"} {
		counter.add(key)
	}
	if got := counter.mostCommon(); !slices.Equal(got, []string{"Bash", "Read", "Grep"}) {
		t.Errorf("mostCommon = %q", got)
	}
	if counter.total() != 6 {
		t.Errorf("total = %d, want 6", counter.total())
	}
}
