//go:build jail

package stale

import (
	"os"
	"path/filepath"
	"slices"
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
	fixture.process(artifacts.StalePID, "", "pfm", "mcp", "serve")
	scan, err := Find(fixture.table(), fixture.binary, gather.ProbeProcess)
	must(t, err)
	if len(scan.Unreadable) != 0 {
		t.Fatalf("scan.Unreadable = %v, want the exited pid skipped, not reported unreadable", scan.Unreadable)
	}
}

func TestHoldCompatibleProxyOwnsDescriptorLifetime(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	handle, err := HoldCompatibleProxy(home)
	must(t, err)
	marker := compatibleProxyMarker(home)
	target, err := compatibleProxyMarkerTarget(home)
	must(t, err)
	info, err := os.Stat(marker)
	must(t, err)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("marker mode = %o, want 600", info.Mode().Perm())
	}
	proc := gather.NewProcFS(filepath.Join(t.TempDir(), "missing-proc-root"))
	links, err := proc.FDLinks(os.Getpid())
	if err != nil || !slices.ContainsFunc(links, func(link gather.FDLink) bool { return link.Target == target }) {
		t.Fatalf("marker descriptor is not live: links=%v err=%v", links, err)
	}
	must(t, handle.Close())
	links, err = proc.FDLinks(os.Getpid())
	if err != nil || slices.ContainsFunc(links, func(link gather.FDLink) bool { return link.Target == target }) {
		t.Fatalf("marker descriptor after close: links=%v err=%v, want absent", links, err)
	}
}
