package doctor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/professor"
)

// adopterRoots maps each directory to the project root that owns it — the
// nearest ancestor with a baseline, a flight worktree standing for the project
// it was cut from, symlinks resolved so two spellings name one project — and
// returns each root once, sorted. A directory under no baseline, or one that no
// longer exists, names no project; one that cannot be inspected for any other
// cause is an UNREADABLE row of its own.
func adopterRoots(cwds []string) (roots, unreadable []string) {
	seenCwd := map[string]bool{}
	seen := map[string]bool{}
	for _, cwd := range cwds {
		cwd = strings.TrimSpace(cwd)
		if cwd == "" || seenCwd[cwd] {
			continue
		}
		seenCwd[cwd] = true
		if cut := strings.Index(filepath.ToSlash(cwd), "/.worktrees/"); cut >= 0 {
			cwd = cwd[:cut]
		}
		if _, err := os.Stat(cwd); err != nil {
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				unreadable = append(unreadable, unreadableCwdRow(cwd, err))
			}
			continue
		}
		root, found, err := professor.ResolveProjectRoot(cwd)
		if err != nil {
			unreadable = append(unreadable, unreadableCwdRow(cwd, err))
			continue
		}
		if !found {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if seen[root] {
			continue
		}
		seen[root] = true
		roots = append(roots, root)
	}
	sort.Strings(roots)
	sort.Strings(unreadable)
	return roots, unreadable
}

// dropIgnoredRoots removes each root doctor.ignoreProjects names, symlinks
// resolved on both sides as adopterRoots resolves its roots, printing one
// IGNORED row per removed root.
func dropIgnoredRoots(stdout io.Writer, roots, ignoredRoots []string) []string {
	ignored := map[string]bool{}
	for _, root := range ignoredRoots {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		ignored[root] = true
	}
	kept := roots[:0:0]
	for _, root := range roots {
		if ignored[root] {
			fmt.Fprintf(stdout, "doctor: project_updates root=%s IGNORED (doctor.ignoreProjects)\n", root)
			continue
		}
		kept = append(kept, root)
	}
	return kept
}

func unreadableCwdRow(cwd string, err error) string {
	return fmt.Sprintf("doctor: warning project_updates cwd=%s UNREADABLE: %v\n", cwd, err)
}
