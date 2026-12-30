// Package omp is omp's capabilities, one type per seam the composition root wires.
package omp

import (
	"context"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/store"
)

type Source struct{}

func (Source) Sync(ctx context.Context, database *store.Store, roots []string, counters *index.Counters) error {
	return index.SyncOMP(ctx, database, roots, counters)
}

type Matcher struct{}

func (Matcher) IsCommand(argv []string, binaries ...string) bool {
	return pfmengine.MatchCommand(pfmengine.OMP, argv, false, binaries...)
}

type HeadlessPlanner struct{}

func (HeadlessPlanner) Plan(request action.HeadlessRequest) (action.HeadlessPlan, error) {
	return action.PlanOMP(request)
}
