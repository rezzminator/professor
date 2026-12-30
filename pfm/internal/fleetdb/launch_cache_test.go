package fleetdb

import (
	"context"
	"path/filepath"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// An omp chat's launch tells 1h, 5m and no choice apart, a later launch replaces the choice, and it moves with
// the session, over a stale one where it lands. The schema version stays.
func TestAnOMPLaunchKeepsItsCacheChoice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	values := paths.Values{StateDB: filepath.Join(t.TempDir(), "state", "pfm.db")}
	wantChoice := func(what, session string, want *bool) {
		t.Helper()
		launches, err := OpenLaunches(ctx, values)
		must(t, err)
		defer closeAndReport(t, launches)
		one, err := launches.LaunchFor(ctx, session)
		must(t, err)
		all, err := launches.All(ctx)
		must(t, err)
		if one != all[session] {
			t.Errorf("%s: LaunchFor reads %+v, All %+v", what, one, all[session])
		}
		got := one.CacheChoice()
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: choice of %s = %+v, want %v", what, session, one, want)
		}
	}
	record := func(session string, long, short bool) {
		t.Helper()
		must(t, RecordLaunch(ctx, values, Launch{
			SessionID: session, Engine: pfmengine.OMP, Account: 1, Cache1H: long, Cache5M: short,
		}, 1))
	}
	record("a", false, false)
	wantChoice("no choice", "a", nil)
	record("a", false, true)
	wantChoice("5m", "a", new(false))
	record("a", true, false)
	wantChoice("1h after 5m", "a", new(true))
	record("a", false, true)
	record("b", true, false)
	must(t, MoveLaunch(ctx, values, pfmengine.OMP, "a", "b", 2))
	wantChoice("5m moved over 1h", "b", new(false))
	record("c", false, false)
	must(t, MoveLaunch(ctx, values, pfmengine.OMP, "c", "b", 3))
	wantChoice("no choice moved over 5m", "b", nil)

	must(t, RecordLaunch(ctx, values, Launch{SessionID: "d", Engine: pfmengine.Claude, Account: 1}, 1))
	wantChoice("Claude's 5m", "d", new(false))
}
