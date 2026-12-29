package installer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstallerLockSerializesInstallsAcrossRootRetirement(t *testing.T) {
	root := filepath.Join(t.TempDir(), "managed")
	unlock, err := lockInstaller(root)
	must(t, err)
	if second, err := lockInstaller(root); err == nil {
		_ = second()
		t.Fatal("concurrent installer acquired the lock")
	}
	must(t, os.RemoveAll(root))
	if second, err := lockInstaller(root); err == nil {
		_ = second()
		t.Fatal("root retirement replaced the lock inode")
	}
	must(t, unlock())
	release, err := lockInstaller(root)
	must(t, err)
	must(t, release())
}
