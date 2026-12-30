package transcript

import (
	"context"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestOMPReadsTheActiveBranch(t *testing.T) {
	path := writeOMP(t, ompRewound()...)
	const want = "U cut the roses\nA cutting\nT bash|{\"command\":\"snip\"}"
	all, err := All(context.Background(), path, string(pfmengine.OMP))
	if err != nil || condensedLines(all) != want {
		t.Errorf("All = %q, %v; want %q", condensedLines(all), err, want)
	}
	for _, row := range []struct {
		count     int
		want      string
		truncated bool
	}{
		{1, "T bash|{\"command\":\"snip\"}", true},
		{2, "A cutting\nT bash|{\"command\":\"snip\"}", true},
		{3, want, false},
		{9, want, false},
	} {
		tail, truncated, err := Tail(context.Background(), path, string(pfmengine.OMP), row.count, 0)
		if err != nil || condensedLines(tail) != row.want || truncated != row.truncated {
			t.Errorf("Tail %d = %q, %v, %v; want %q, %v", row.count, condensedLines(tail), truncated, err, row.want,
				row.truncated)
		}
	}
}
