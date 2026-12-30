package transcript

import (
	"context"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A parent the file lost cuts no history: the branch goes on from the entry written before.
func TestOMPTailGoesOnPastAMissingParent(t *testing.T) {
	lines := ompRewound()
	lines[5] = strings.Replace(lines[5], `"parentId":"a1"`, `"parentId":"lost"`, 1)
	path := writeOMP(t, lines...)
	tail, _, err := Tail(context.Background(), path, string(pfmengine.OMP), 9, 0)
	const want = "U cut the roses\nA left behind\nU never asked\nA cutting\nT bash|{\"command\":\"snip\"}"
	if err != nil || condensedLines(tail) != want {
		t.Errorf("Tail = %q, %v; want %q", condensedLines(tail), err, want)
	}
}
