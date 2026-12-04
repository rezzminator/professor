package hookentry

import (
	"context"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// syncReloadRule keeps Herdr's Claude override carrying pfm's plugin-reload
// rule (herdr.SyncReloadRule) on Claude's SessionStart, and on no other event.
// A failure is logged and never changes the event's own report.
func (reporter *herdrReporter) syncReloadRule(ctx context.Context) {
	if reporter.options.engine != pfmengine.Claude || reporter.options.event != herdr.EventStart ||
		reporter.deps.syncReloadRule == nil || !reporter.hostHasHerdr() {
		return
	}
	if err := reporter.deps.syncReloadRule(ctx); err != nil {
		reporter.warn(
			"pfm internal herdr-state %s: herdr plugin-reload rule: %v (fail-open)",
			reporter.options.event,
			err,
		)
	}
}

// herdrReloadDeps is the reload-rule seam of herdrDeps: syncReloadRule is nil
// where a test wants no door.
type herdrReloadDeps struct {
	syncReloadRule func(ctx context.Context) error
}

// herdrReloadRuleDeps is the real seam over env: a host whose home cannot be
// resolved fails the sync with that error, never passes it as nothing to do.
func herdrReloadRuleDeps(env paths.Env) herdrReloadDeps {
	return herdrReloadDeps{syncReloadRule: func(ctx context.Context) error {
		home, err := paths.HomeFrom(env)
		if err != nil {
			return err
		}
		_, _, err = herdr.SyncReloadRule(ctx, home, env)
		return err
	}}
}
