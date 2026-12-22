package paths

import (
	"os"
	"path/filepath"
	"strings"
)

// HomeRelative is dir as a `~/`-relative path under this home, or "" when dir is the home itself or
// outside it.
func (values Values) HomeRelative(dir string) string {
	rel, err := filepath.Rel(values.Home, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return "~/" + filepath.ToSlash(rel)
}

// HomeRelativeCWD is HomeRelative of the working directory, "" when it cannot be read.
func (values Values) HomeRelativeCWD() string {
	current, err := os.Getwd()
	if err != nil {
		return ""
	}
	return values.HomeRelative(current)
}

// ExpandHomeDir is a `~/x` project directory under this home when it exists, the home when it does not
// (the counterpart of the directory another machine started from); any other path comes back as given.
func (values Values) ExpandHomeDir(requested string) string {
	rest, ok := strings.CutPrefix(requested, "~/")
	if !ok {
		return requested
	}
	if dir := filepath.Join(values.Home, rest); isDir(dir) {
		return dir
	}
	return values.Home
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
