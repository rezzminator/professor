package hookentry

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// gitGuardCloneName is the folder git makes for source when the command names
// none (git's guess_dir_name): the last component, without .git or .bundle,
// and with .git for a bare clone.
func gitGuardCloneName(source string, bare bool) string {
	s := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(source, "/"), "/.git"), "/")
	if _, after, url := strings.Cut(s, "://"); url {
		s = after
		if !strings.Contains(s, "/") {
			s, _, _ = strings.Cut(s, ":")
		}
	}
	s = s[strings.LastIndexAny(s, "/:")+1:]
	s = strings.TrimSuffix(strings.TrimSuffix(s, ".git"), ".bundle")
	if s != "" && bare {
		s += ".git"
	}
	return s
}

// gitGuardPhysical is the absolute path the kernel reaches by path: every
// symlink resolved before a following `..`, a missing tail kept. ok is false
// for one that cannot be resolved, a dangling symlink included. paths.
// PhysicalPath cleans `..` away lexically first, which would let
// `link/../x` pass as outside the repository the link leads into.
func gitGuardPhysical(path string) (string, bool) {
	resolved := string(filepath.Separator)
	for _, element := range strings.Split(path, "/") {
		switch element {
		case "", ".":
		case "..":
			resolved = filepath.Dir(resolved)
		default:
			next := filepath.Join(resolved, element)
			target, err := filepath.EvalSymlinks(next)
			switch {
			case err == nil:
				next = target
			case !errors.Is(err, fs.ErrNotExist):
				return "", false
			default:
				if _, err := os.Lstat(next); !errors.Is(err, fs.ErrNotExist) {
					return "", false
				}
			}
			resolved = next
		}
	}
	return resolved, true
}

// gitGuardRepository is the git repository holding dir: a checkout's top
// level, or a bare repository (a HEAD file beside objects/); "" for none.
func gitGuardRepository(dir string) string {
	if top := gitGuardTopLevel(dir); top != "" {
		return top
	}
	for current := dir; ; {
		head, headErr := os.Stat(filepath.Join(current, "HEAD"))
		objects, objectsErr := os.Stat(filepath.Join(current, "objects"))
		if headErr == nil && objectsErr == nil && head.Mode().IsRegular() && objects.IsDir() {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current {
			return ""
		}
		current = parent
	}
}
