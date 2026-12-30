package digest

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// isLink reports whether path is a symbolic link, dangling or not.
func isLink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

// resolvedPath is path absolute with every symlink resolved, or absolute as
// it stands when it cannot be resolved.
func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if absolute, err := filepath.Abs(path); err == nil {
		return absolute
	}
	return path
}

// uniqueResolved is paths resolved, each once, in first-seen order.
func uniqueResolved(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, path := range paths {
		path = resolvedPath(path)
		if !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

// joinErrors is errs' messages joined by spaces.
func joinErrors(errs []error) string {
	texts := make([]string, len(errs))
	for at, err := range errs {
		texts[at] = err.Error()
	}
	return strings.Join(texts, " ")
}
