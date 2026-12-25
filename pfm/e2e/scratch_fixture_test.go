//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// upgradeWidth is how many release-upgrade e2e run side by side. Each update
// compiles and links pfm across procs, so one per three of them; their trees
// share the fence's capped /tmp, so at most four.
func upgradeWidth(procs int) int {
	return max(1, min(procs/3, 4))
}

var upgradeSlot = make(chan struct{}, upgradeWidth(runtime.GOMAXPROCS(0)))

// holdUpgradeSlot waits for a slot and frees it after the test's own
// temporary directories are gone (the cleanup registered first runs last).
func holdUpgradeSlot(t *testing.T) {
	t.Helper()
	upgradeSlot <- struct{}{}
	t.Cleanup(func() { <-upgradeSlot })
}

func TestUpgradeWidth(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		procs int
		want  int
	}{
		{1, 1},
		{5, 1},
		{6, 2},
		{11, 3},
		{12, 4},
		{15, 4},
		{64, 4},
	} {
		if got := upgradeWidth(row.procs); got != row.want {
			t.Errorf("upgradeWidth(%d) = %d, want %d", row.procs, got, row.want)
		}
	}
}

type sharedBinary struct {
	once sync.Once
	path string
	err  error
}

var (
	baseBinaries sync.Map // base and tag -> *sharedBinary
	// baseBuild keeps one of them compiling at a time: go's work directory is
	// on the fence's capped /tmp.
	baseBuild sync.Mutex
)

// baseBinary is the pfm that fixture's HEAD (base's tree, "" the tree under
// test) builds to, stamped tag. Every fixture staged from one base holds the
// same source, so it is built once per run and shared read-only; a home takes
// its own copy.
func baseBinary(t *testing.T, fixture, base, tag string) string {
	t.Helper()
	if e2eStageRoot == "" {
		t.Fatal("e2e stage root was not made")
	}
	entry, _ := baseBinaries.LoadOrStore(base+"/"+tag, &sharedBinary{})
	shared := entry.(*sharedBinary)
	shared.once.Do(func() {
		baseBuild.Lock()
		defer baseBuild.Unlock()
		shared.path = filepath.Join(e2eStageRoot, "base-"+base+"-"+tag, "pfm")
		// -w: no test reads a base build's debug data.
		flags := []string{"-ldflags", "-w -X main.version=" + tag + " " + testjail.BoundFloorLinkFlag}
		// A released base may predate the link-time floor and know the tag alone;
		// the tree under test does not need it, and the tag would recompile the module.
		if base != "" {
			flags = append(flags, "-tags", "pfmfloor")
		}
		if err := testjail.GoBuild(filepath.Join(fixture, "pfm"), shared.path, "./cmd/pfm", flags...); err != nil {
			shared.err = fmt.Errorf("build %s: %w", tag, err)
			return
		}
		shared.err = os.Chmod(shared.path, 0o500)
	})
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.path
}

// cheapGitObjects makes a fixture repository store its objects uncompressed
// and unsynced and never repack them: the tests read what is committed, never
// how it is stored.
func cheapGitObjects(repo string) error {
	config, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open the fixture repository config: %w", err)
	}
	_, err = config.WriteString("[core]\n\tcompression = 0\n\tfsync = none\n[gc]\n\tauto = 0\n")
	if closeErr := config.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write the fixture repository config of %s: %w", repo, err)
	}
	return nil
}

// borrowGitObjects lets repo read lender's objects, so what both commit is
// written once. lender must outlive repo.
func borrowGitObjects(repo, lender string) error {
	alternates := filepath.Join(repo, ".git", "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte(filepath.Join(lender, ".git", "objects")+"\n"), 0o600); err != nil {
		return fmt.Errorf("borrow the git objects of %s into %s: %w", lender, repo, err)
	}
	return nil
}
