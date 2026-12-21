package professor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Adopted is one Professor-adopted project on this host: its directory name
// and its absolute root.
type Adopted struct {
	Name, Root string
}

// adoptedSkipSegments are path segments under which no adopted project is
// listed: a flight worktree, a workbench, a clone farm, a state or cache
// tree, the trash. A candidate is cut at the first one, so a chat in
// {project}/.worktrees/{flight} names {project}.
var adoptedSkipSegments = map[string]bool{
	".worktrees": true, ".workbenches": true, "clones": true, ".local": true, ".cache": true, ".Trash": true,
}

// IsAdopted reports whether dir holds .professor/baseline.json or
// .professor/manifest.json; a .professor holding only saved research is not
// adopted. A marker that cannot be inspected for any cause but absence is an
// error, never "not adopted".
func IsAdopted(dir string) (bool, error) {
	for _, path := range []string{BaselinePath(dir), filepath.Join(dir, ".professor", "manifest.json")} {
		info, err := os.Stat(path)
		switch {
		case err == nil:
			if info.Mode().IsRegular() {
				return true, nil
			}
		case !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return false, fmt.Errorf("inspect %s: %w", path, err)
		}
	}
	return false, nil
}

// AdoptedProjects is every adopted project owning one of candidates (a chat's
// working directory) or found in a searchDirs entry (the directory itself and
// each directory directly inside it), sorted by root, symlinks resolved. A root
// nested inside another adopted project names its outermost one. Never listed:
// home itself, a root in exclude (the Professor clone), a root inside a skipped
// segment. An absent candidate names nothing; each one that cannot be
// inspected is an error joined into the returned one, the others still listed.
func AdoptedProjects(home string, candidates, searchDirs, exclude []string) ([]Adopted, error) {
	var failures []error
	dirs := append([]string{}, candidates...)
	for _, dir := range searchDirs {
		dirs = append(dirs, dir)
		entries, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("read search directory %s: %w", dir, err))
		}
		for _, entry := range entries {
			// A symlink may name a project directory; adoptedRoot resolves it.
			if entry.IsDir() || entry.Type()&fs.ModeSymlink != 0 {
				dirs = append(dirs, filepath.Join(dir, entry.Name()))
			}
		}
	}
	skip := map[string]bool{paths.PhysicalPath(home): true}
	for _, root := range exclude {
		if strings.TrimSpace(root) != "" {
			skip[paths.PhysicalPath(root)] = true
		}
	}
	looked, outerOf, seen := map[string]bool{}, map[string]string{}, map[string]bool{}
	var projects []Adopted
	for _, dir := range dirs {
		if looked[dir] {
			continue
		}
		looked[dir] = true
		root, found, err := adoptedRoot(dir, home)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if !found {
			continue
		}
		outer, known := outerOf[root]
		if !known {
			if outer, err = outermostAdopted(root, home); err != nil {
				failures = append(failures, err)
				continue
			}
			outerOf[root] = outer
		}
		if outer != "" {
			root = outer
		}
		if skip[root] || seen[root] {
			continue
		}
		seen[root] = true
		projects = append(projects, Adopted{Name: filepath.Base(root), Root: root})
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].Root < projects[j].Root })
	return projects, errors.Join(failures...)
}

// adoptedRoot is the nearest adopted directory at or above dir, cut at its
// first skipped segment, symlinks resolved; found is false under none.
func adoptedRoot(dir, home string) (string, bool, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", false, nil
	}
	dir = cutSkippedSegment(filepath.Clean(dir), home)
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("inspect %s: %w", dir, err)
	}
	for current := dir; ; current = filepath.Dir(current) {
		adopted, err := IsAdopted(current)
		if err != nil {
			return "", false, err
		}
		if adopted {
			return paths.PhysicalPath(current), true, nil
		}
		if filepath.Dir(current) == current {
			return "", false, nil
		}
	}
}

// outermostAdopted is the outermost adopted directory holding root, below home
// (or below the filesystem root outside home); "" when none does.
func outermostAdopted(root, home string) (string, error) {
	home = paths.PhysicalPath(home)
	outer := ""
	for current := filepath.Dir(root); current != home; current = filepath.Dir(current) {
		adopted, err := IsAdopted(current)
		if err != nil {
			return "", err
		}
		if adopted {
			outer = current
		}
		if filepath.Dir(current) == current {
			break
		}
	}
	return outer, nil
}

// cutSkippedSegment cuts dir at its first skipped segment; home's own
// segments are never judged, so a home named like a backup still lists.
func cutSkippedSegment(dir, home string) string {
	segments := strings.Split(dir, string(filepath.Separator))
	first := 0
	for _, prefix := range []string{filepath.Clean(home), paths.PhysicalPath(home)} {
		if prefix != string(filepath.Separator) && strings.HasPrefix(dir, prefix+string(filepath.Separator)) {
			first = len(strings.Split(prefix, string(filepath.Separator)))
			break
		}
	}
	for index := first; index < len(segments); index++ {
		segment := segments[index]
		lower := strings.ToLower(segment)
		if adoptedSkipSegments[segment] || strings.Contains(lower, "backup") || strings.HasSuffix(lower, ".bak") {
			if cut := strings.Join(segments[:index], string(filepath.Separator)); cut != "" {
				return cut
			}
			return string(filepath.Separator)
		}
	}
	return dir
}
