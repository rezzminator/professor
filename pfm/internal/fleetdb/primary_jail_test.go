//go:build jail

package fleetdb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// PrimaryAccount reads the database first and the ~/.claude-primary mirror
// only when the database has no row.
func TestPrimaryAccountPrefersTheDatabaseOverTheMirror(t *testing.T) {
	t.Parallel()
	state, values := openFileTestStore(t)
	ctx := context.Background()

	wantPrimary(t, values, 0, false)
	mirror := filepath.Join(values.Home, ".claude-primary")
	must(t, os.MkdirAll(filepath.Dir(mirror), 0o700))
	must(t, os.WriteFile(mirror, []byte("1\n"), 0o600))
	wantPrimary(t, values, 1, true)
	must(t, state.SetMeta(ctx, PrimaryAccountKey, "2", 99))
	wantPrimary(t, values, 2, true) // the database outranks a stale mirror
}

// TestClaudePrimaryAccountSurfacesAQueryFailureNotNotFound is item 4's
// regression: a database that IS present and opens fine but whose query
// fails for a reason other than sql.ErrNoRows (here, a corrupted schema —
// the meta table itself is gone) used to fold into found=false the same way
// "nothing recorded yet" does, so a caller checking only found silently
// treated a broken shared store as an operator who never set a primary
// account, and answered every query with the roster's first configured
// account instead of surfacing the outage.
func TestClaudePrimaryAccountSurfacesAQueryFailureNotNotFound(t *testing.T) {
	t.Parallel()
	state, values := openFileTestStore(t)
	ctx := context.Background()
	must(t, state.SetMeta(ctx, PrimaryAccountKey, "2", 99))
	run(t, state, "DROP TABLE meta")
	must(t, state.Close())
	account, found, err := ClaudePrimaryAccount(ctx, values)
	if err == nil {
		t.Fatalf("ClaudePrimaryAccount() over a broken schema returned no error (account=%d, found=%v)", account, found)
	}
	if found {
		t.Fatalf("ClaudePrimaryAccount() reported found=true alongside an error: %v", err)
	}
}
