package action

import (
	"os"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestMain gives this package a short, canonical TMPDIR before any test builds
// a path from it. See internal/testjail for why both properties matter. The
// tests start in the jail directory, so a launch that reads its own directory's
// settings never reaches the checkout. The
// launch watch polls at test speed: every fake chat settles on its third read.
func TestMain(m *testing.M) {
	launchPoll = time.Millisecond
	os.Exit(testjail.RunInJail(m))
}
