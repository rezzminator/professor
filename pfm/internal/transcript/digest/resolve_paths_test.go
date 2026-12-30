package digest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUniqueResolvedKeepsOnePathPerFile(t *testing.T) {
	root := resolvedPath(t.TempDir())
	file, link, dangling := filepath.Join(root, "b"), filepath.Join(root, "a"), filepath.Join(root, "c")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{link: file, dangling: filepath.Join(root, "gone")} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	// A path that resolves to nothing stands as it is.
	if got := uniqueResolved([]string{dangling, link, file, dangling}); !slices.Equal(got, []string{dangling, file}) {
		t.Errorf("uniqueResolved = %q, want %q", got, []string{dangling, file})
	}
	for path, want := range map[string]bool{link: true, dangling: true, file: false, filepath.Join(root, "no"): false} {
		if got := isLink(path); got != want {
			t.Errorf("isLink(%s) = %v, want %v", path, got, want)
		}
	}
}
