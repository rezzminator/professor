package herdr

import (
	"context"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
)

type patientKey struct{}

// Patient marks ctx as a caller that would rather wait out a slow Herdr than
// lose its request: a state reporter or the blinker. Its exchanges may take up
// to ReportDeadline each, still ended by ctx's own deadline, so a loaded Herdr
// that answers inside the caller's budget is not cut off at the short default.
func Patient(ctx context.Context) context.Context { return context.WithValue(ctx, patientKey{}, true) }

// exchangeLimits is the dial and I/O bound of one exchange under ctx, limit
// being the I/O bound the request asks for.
func exchangeLimits(ctx context.Context, limit time.Duration) (dial, exchange time.Duration) {
	if ctx.Value(patientKey{}) == nil {
		return clock.Bound(dialTimeout), clock.Bound(limit)
	}
	return clock.Bound(ReportDeadline), clock.Bound(max(limit, ReportDeadline))
}
