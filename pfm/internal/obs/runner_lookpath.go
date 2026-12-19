package obs

import (
	"context"
	"log/slog"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// LookPath records runner.lookpath: INFO with the resolved path, WARN with
// err on a miss — an absent optional binary is an answer, not a failure of
// the door, and the caller decides what it means. Scoped to ScopedRunner's ctx
// when the wrapper was built with one, else the unscoped process logger (see
// Runner's doc comment).
func (runner loggedRunner) LookPath(name string) (string, error) {
	return runner.recordLookup(name, func() (string, error) { return runner.next.LookPath(name) })
}

// LookPathIn is deps.LookPathIn over next, recorded as LookPath is: one
// runner.lookpath for the whole search of pathList (deps.PathListLooker), not
// one WARN per folder that lacks name.
func (runner loggedRunner) LookPathIn(name, pathList string) (string, error) {
	return runner.recordLookup(name, func() (string, error) { return deps.LookPathIn(runner.next, name, pathList) })
}

// recordLookup runs lookup and records its runner.lookpath for name.
func (runner loggedRunner) recordLookup(name string, lookup func() (string, error)) (string, error) {
	ctx := runner.lookupCtx
	if ctx == nil {
		ctx = context.Background()
	}
	started := current(ctx).timing.Now()
	path, err := lookup()
	record(ctx, compRunner, "runner.lookpath", errorLevel(err, slog.LevelWarn), started, err,
		slog.String("argv", name), slog.String("path", path))
	return path, err
}
