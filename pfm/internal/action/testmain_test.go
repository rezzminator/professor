package action

import (
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestMain gives this package a short, canonical TMPDIR before any test builds
// a path from it. See internal/testjail for why both properties matter. The
// tests start in the jail directory, so a launch that reads its own directory's
// settings never reaches the checkout.
func TestMain(m *testing.M) {
	os.Exit(testjail.RunInJail(m))
}
