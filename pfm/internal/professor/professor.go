// Package professor is the blueprint's template store: it scaffolds a project once, pins its baseline, reports drift against the store, and prints the project-side doctor row.
//
// professor.go: StubStoreRunnerForTest, the seam every store git call crosses, and WithStoreSHAMemo.
// adopted.go: IsAdopted and AdoptedProjects, this host's Professor-adopted projects from chat and search directories.
// baseline.go: the project's baseline file: Load, Save, BaselinePath, PinSummary.
// project.go: ResolveProjectRoot and PrintDoctor, the project-side doctor row and its report.
// project_decisions.go: the keep and accept decisions on report rows and their human output.
// project_gone.go: goneOrMoved and the DEPRECATED rows, a template the store no longer holds.
// project_open.go: OpenProjectRowsWithContext, the rows a project's report still holds open.
// project_renamed.go: the MOVED rows, a template a release renamed, and where the project's copy goes.
// project_updates.go: RunProjectUpdates, each UPDATED row's diff and the commits since its pin.
// render.go: RenderScaffold, filling a scaffold's tokens from the manifest answers.
// render_tokens.go: finding, substituting and reporting install-time tokens, a shell ${NAME} left alone.
// scaffold.go: Scaffold, deploying the store's mapped templates into a project once.
// source_repo.go: DiscoverSourceRepo and IsSourceRepo, finding the source clone without git.
// store.go: ResolveStore and InspectStore, the template store, its SHA and its git calls.
// update_dispatch.go: RunProjectUpdate, the `pfm update` verbs on a project.
package professor

import (
	"context"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// storeRunner runs every git call the store makes; StubStoreRunnerForTest swaps it.
var storeRunner deps.Runner = obs.Runner(deps.RealRunner{})

// StubStoreRunnerForTest replaces the store's git runner and returns the call
// that restores the one it replaced, so a test reads a store its fake git built.
func StubStoreRunnerForTest(runner deps.Runner) func() {
	previous := storeRunner
	storeRunner = runner
	return func() { storeRunner = previous }
}

type storeSHAMemoKey struct{}

// WithStoreSHAMemo makes the reports built under the returned context ask git
// for a blueprint store's revision once per store root.
func WithStoreSHAMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, storeSHAMemoKey{}, &sync.Map{})
}

func memoizedStoreSHA(ctx context.Context, root string, runner deps.Runner) (string, error) {
	memo, ok := ctx.Value(storeSHAMemoKey{}).(*sync.Map)
	if !ok {
		return storeSHAWithContext(ctx, root, runner)
	}
	once, _ := memo.LoadOrStore(root, sync.OnceValues(func() (string, error) {
		return storeSHAWithContext(ctx, root, runner)
	}))
	sha, err := once.(func() (string, error))()
	if err != nil {
		memo.Delete(root) // a failed read is asked again
	}
	return sha, err
}
