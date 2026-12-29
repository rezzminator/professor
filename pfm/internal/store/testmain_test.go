package store

import (
	"io"
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestMain gives this package a short, canonical TMPDIR and a jailed PFM_HOME
// before any test builds a path from either. See internal/testjail for why.
func TestMain(m *testing.M) { os.Exit(testjail.Run(m)) }

// must ends the test on an error no case expects.
func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// closeAndReport closes what a test opened; a failed close fails it.
func closeAndReport(t testing.TB, closer io.Closer) {
	t.Helper()
	if err := closer.Close(); err != nil {
		t.Error(err)
	}
}
