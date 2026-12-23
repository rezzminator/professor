package compose

import (
	"maps"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/filestat"
	"github.com/rezzminator/professor/pfm/internal/gitroot"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// projectName is the project label a chat lists under: the basename of the
// repository its cwd belongs to (gitroot.RepoRoot), so a chat in a linked
// worktree or a repo subdirectory files under the repo. "?" names a cwd with
// no usable basename. A row's CWD stays the literal cwd; only the label moves.
func projectName(cwd string) string {
	return resolveProject(cwd).name
}

// projectRef is one cwd's repository root and the label derived from it.
type projectRef struct {
	root, name string
}

func resolveProject(cwd string) projectRef {
	root, name := gitroot.Project(cwd)
	return projectRef{root: root, name: name}
}

// projectNames memoizes resolveProject per cwd for one compose run: hundreds
// of rows share a handful of cwds, and each resolution reads the filesystem.
// A nil map resolves without caching.
type projectNames struct {
	resolved map[string]projectRef
	benches  []workbench.Bench
}

func (names projectNames) resolve(cwd string) projectRef {
	if ref, found := names.resolved[cwd]; found {
		return ref
	}
	ref := resolveProject(cwd)
	if cwd != "" && len(names.benches) != 0 {
		if bench, found := workbench.Owner(names.benches, cwd); found {
			ref = projectRef{root: bench.Dir, name: bench.Key}
		}
	}
	if names.resolved != nil {
		names.resolved[cwd] = ref
	}
	return ref
}

// warm resolves every distinct cwd side by side, for a pass about to ask for
// them one at a time.
func (names projectNames) warm(cwds map[string]struct{}) {
	distinct := slices.Collect(maps.Keys(cwds))
	refs := make([]projectRef, len(distinct))
	uncached := projectNames{benches: names.benches}
	filestat.Each(len(distinct), 32, func(index int) { refs[index] = uncached.resolve(distinct[index]) })
	for index, cwd := range distinct {
		names.resolved[cwd] = refs[index]
	}
}

func (names projectNames) of(cwd string) string {
	return names.resolve(cwd).name
}

// ProjectOf is the project a chat started in cwd lists under and that
// project's root, through the workbench that owns cwd when benches name one,
// as Compose would file the chat's row.
func ProjectOf(cwd string, benches []workbench.Bench) (name, root string) {
	ref := projectNames{benches: benches}.resolve(cwd)
	return ref.name, ref.root
}

// Output contains the rows plus project metadata. Composition reads the kill
// list; the store owns persistence and expiry of /clear prompt baselines.
type Output struct {
	Rows         []Row
	ProjectDirs  map[string]string
	ProjectOrder []string
	// Spaces is Input.Spaces, handed on so Herdr placement files a chat the
	// rows do not list (a resume the default view caps out) in its space.
	Spaces          map[string]string
	KilledCount     int
	SuppressedCount int

	includeNewClaude   bool
	includeNewCodex    bool
	includeNewOpenCode bool
	primaryAccount     int
	primaryCodex       int
	primaryOpenCode    int
	fallbackDir        string
	projects           projectNames
	liveClaims         store.LiveClaims
}

// LiveClaims names the Claude sessions and Codex lineage roots this output
// draws as live rows, which it never draws as resumable: the claims
// store.HiddenChats.Counts counts the default view's hidden chats around.
func (output Output) LiveClaims() store.LiveClaims {
	return output.liveClaims
}
