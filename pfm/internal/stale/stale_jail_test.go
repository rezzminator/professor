//go:build jail

package stale

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/hostfixture"
)

// A pid gone between the listing and the image read is skipped: Unreadable is
// for a live process (hostfixture case 9, StaleArtifacts).
func TestFindSkipsAnExitedPfmProcessInsteadOfReportingItUnreadable(t *testing.T) {
	// Not parallel: StaleArtifacts uses t.Setenv.
	artifacts := hostfixture.StaleArtifacts(t)
	fixture := newFixture(t)
	fixture.process(artifacts.StalePID, "", "pfm", "chat", "watch")
	scan, err := Find(fixture.table(), fixture.binary, gather.ProbeProcess)
	must(t, err)
	if len(scan.Unreadable) != 0 {
		t.Fatalf("scan.Unreadable = %v, want the exited pid skipped, not reported unreadable", scan.Unreadable)
	}
}
