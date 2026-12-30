//go:build jail

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestSchema9CacheGainsTheWriteCountAndAnOlderBinarysWritesMoveIt: a cache an
// older pfm left at schema 9 gains row_seq and moves to schema 10, its rows
// kept; a write made the way that binary writes (the connection it still
// holds, its explicit column lists) reaches a held Store's next read.
func TestSchema9CacheGainsTheWriteCountAndAnOlderBinarysWritesMoveIt(t *testing.T) {
	dbPath := setStoreTestJail(t)
	ctx := context.Background()
	must(t, os.MkdirAll(filepath.Dir(dbPath), 0o700))
	older, err := sql.Open("sqlite", dbPath)
	must(t, err)
	t.Cleanup(func() { _ = older.Close() })
	for _, statement := range append(slices.Clone(migrations[:9]), "PRAGMA user_version=9",
		"INSERT INTO transcripts(uuid,path,cwd) VALUES('old','/p/old.jsonl','/w')") {
		if _, err := older.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}

	held := openFileTestStore(t, WithRowCache())
	t.Cleanup(func() { _ = held.Close() })
	assertSchemaVersion(t, held, 10)
	states := func(want ...string) {
		t.Helper()
		if got := transcriptStates(t, ctx, held); !slices.Equal(got, want) {
			t.Fatalf("transcripts = %q, want %q (database %s)", got, want, dbPath)
		}
	}
	states("old superseded=false size=0")
	for _, statement := range []string{
		"INSERT INTO transcripts(uuid,path,cwd) VALUES('new','/p/new.jsonl','/w')",
		"UPDATE transcripts SET size=5 WHERE uuid='old'",
	} {
		if _, err := older.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	states("new superseded=false size=0", "old superseded=false size=5")
}

func TestOpenMigratesAndReopensIdempotently(t *testing.T) {
	testwait.ExactBusyTimeout(t) // the shipped busy_timeout is asserted
	dbPath := setStoreTestJail(t)
	ctx := context.Background()

	first := openFileTestStore(t)
	if got := first.Path(); got != dbPath {
		t.Fatalf("Path() = %q, want %q", got, dbPath)
	}
	assertSchemaVersion(t, first, SchemaVersion)
	assertTables(t, first, []string{
		"chat_summaries",
		"cx_names",
		"epic_injections",
		"meta",
		"oc_sessions",
		"omp_sessions",
		"rollouts",
		"row_seq",
		"transcripts",
	})
	if _, err := os.Stat(dbPath + ".bak-before-v1"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh cache backup=%v", err)
	}
	assertPragmas(t, first)
	if got := first.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}
	if err := first.SetMeta(ctx, "migration_sentinel", "preserved"); err != nil {
		t.Fatalf("SetMeta() error = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}

	second := openFileTestStore(t)
	t.Cleanup(func() { _ = second.Close() })
	assertSchemaVersion(t, second, SchemaVersion)
	assertPragmas(t, second)
	value, found, err := second.Meta(ctx, "migration_sentinel")
	if err != nil {
		t.Fatalf("Meta() error = %v", err)
	}
	if !found || value != "preserved" {
		t.Fatalf("Meta() = %q, %v, want %q, true", value, found, "preserved")
	}
}

func TestOpenUsesConfiguredStateAndCacheDatabases(t *testing.T) {
	setStoreTestJail(t)
	home := os.Getenv(paths.EnvHome)
	statePath := filepath.Join(home, "custom", "state.db")
	cachePath := filepath.Join(home, "custom", "cache.db")
	t.Setenv(paths.EnvStateDB, statePath)
	t.Setenv(paths.EnvCacheDB, cachePath)
	seed := openFileTestStore(t)
	must(t, seed.SetMeta(context.Background(), "location", "configured"))
	must(t, seed.Close())
	if err := fleetdb.RecordLaunch(context.Background(), paths.Values{StateDB: statePath}, fleetdb.Launch{
		SessionID: "11111111-1111-4111-8111-111111111111", Engine: "cc", Account: 2,
	}, 1); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(home, "pfm.config.json")
	content := []byte(`{"version":2,"state":{"db":"` + statePath + `","cacheDb":"` + cachePath + `"}}`)
	must(t, os.WriteFile(configPath, content, 0o600))
	t.Setenv(paths.EnvConfig, configPath)
	t.Setenv(paths.EnvStateDB, "")
	t.Setenv(paths.EnvCacheDB, "")
	opened := openFileTestStore(t)
	defer func() { _ = opened.Close() }()
	if opened.Path() != cachePath || opened.state.Path() != statePath {
		t.Fatalf("opened state/cache = %q/%q, want %q/%q", opened.state.Path(), opened.Path(), statePath, cachePath)
	}
	value, found, err := opened.Meta(context.Background(), "location")
	if err != nil || !found || value != "configured" {
		t.Fatalf("cache row = %q, %v, %v", value, found, err)
	}
	launches, err := fleetdb.OpenLaunches(context.Background(), paths.Values{StateDB: statePath})
	must(t, err)
	defer func() { _ = launches.Close() }()
	launch, err := launches.LaunchFor(context.Background(), "11111111-1111-4111-8111-111111111111")
	if err != nil || launch.Account != 2 {
		t.Fatalf("state row = %+v, %v", launch, err)
	}
	for _, file := range []string{paths.DefaultStateDB(home), paths.DefaultCacheDB(home)} {
		if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("default database %s exists: %v", file, err)
		}
	}
}

func TestOpenStatePathsPrecedenceAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name, config, stateEnv, cacheEnv string
		wantError                        string
	}{
		{name: "env wins", config: `{"version":2,"state":{"db":"~/configured-state.db","cacheDb":"~/configured-cache.db"}}`, stateEnv: "env-state.db", cacheEnv: "env-cache.db"},
		{name: "defaults", config: `{"version":2}`},
		{name: "broken config", config: "not json", wantError: "resolve store paths"},
		{name: "both env skip broken config", config: "not json", stateEnv: "env-state.db", cacheEnv: "env-cache.db"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setStoreTestJail(t)
			home := os.Getenv(paths.EnvHome)
			must(t, os.MkdirAll(home, 0o700))
			configPath := filepath.Join(home, "pfm.config.json")
			must(t, os.WriteFile(configPath, []byte(tc.config), 0o600))
			t.Setenv(paths.EnvConfig, configPath)
			stateEnv, cacheEnv := tc.stateEnv, tc.cacheEnv
			if stateEnv != "" {
				stateEnv = filepath.Join(home, stateEnv)
				cacheEnv = filepath.Join(home, cacheEnv)
			}
			t.Setenv(paths.EnvStateDB, stateEnv)
			t.Setenv(paths.EnvCacheDB, cacheEnv)
			opened, err := Open()
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) ||
					!strings.Contains(err.Error(), configPath) {
					t.Fatalf("Open() error = %v, want %q and config path", err, tc.wantError)
				}
				for _, file := range []string{paths.DefaultStateDB(home), paths.DefaultCacheDB(home)} {
					if _, statErr := os.Stat(file); !errors.Is(statErr, os.ErrNotExist) {
						t.Fatalf("database created at %s: %v", file, statErr)
					}
				}
				return
			}
			must(t, err)
			defer func() { _ = opened.Close() }()
			wantState, wantCache := paths.DefaultStateDB(home), paths.DefaultCacheDB(home)
			if stateEnv != "" {
				wantState = stateEnv
				wantCache = cacheEnv
			}
			if opened.state.Path() != wantState || opened.Path() != wantCache {
				t.Fatalf(
					"opened state/cache = %q/%q, want %q/%q",
					opened.state.Path(),
					opened.Path(),
					wantState,
					wantCache,
				)
			}
		})
	}
}

func TestCacheV9AdoptsBeforeDroppingHiddenAndBacksUp(t *testing.T) {
	path := setStoreTestJail(t)
	ctx := context.Background()
	seedOlderCache(t, path, 8, "INSERT INTO hidden(id,engine,hidden_at) VALUES('adopt-me','cc',77)")
	s, err := OpenContext(ctx)
	must(t, err)
	defer closeAndReport(t, s)
	assertSchemaVersion(t, s, SchemaVersion)
	assertTables(
		t,
		s,
		[]string{
			"chat_summaries",
			"cx_names",
			"epic_injections",
			"meta",
			"oc_sessions",
			"omp_sessions",
			"rollouts",
			"row_seq",
			"transcripts",
		},
	)
	if got, found, err := s.Meta(ctx, adoptedKillsMeta); err != nil || !found || got != "1" {
		t.Fatalf("adoption flag=%q,%v,%v", got, found, err)
	}
	killed, err := s.state.KilledAt(ctx)
	if err != nil || killed["adopt-me"] != 77 {
		t.Fatalf("adopted kill=%v,%v", killed, err)
	}
	backup, err := sql.Open("sqlite", path+".bak-before-v9")
	must(t, err)
	defer closeAndReport(t, backup)
	var count int
	if err := backup.QueryRow("SELECT count(*) FROM hidden WHERE id='adopt-me'").
		Scan(&count); err != nil ||
		count != 1 {
		t.Fatalf("backup hidden=%d,%v", count, err)
	}
}

// TestConcurrentOpensUpgradeOnce is the post-upgrade stampede: the statusline,
// the picker and every other opener reach a v7 cache at once. Each
// must see the version the previous migrator left, never re-apply v8's ALTER
// TABLE or adopt from a hidden table another opener already dropped.
func TestConcurrentOpensUpgradeOnce(t *testing.T) {
	for round := 0; round < 6; round++ {
		path := setStoreTestJail(t)
		ctx := context.Background()
		seedOlderCache(t, path, 7, "INSERT INTO hidden(id,engine,hidden_at) VALUES('race','cc',9)")
		// The shared pfm.db already exists after an upgrade; its first-creation
		// race is sqlitedb's, not this migration's.
		resolved, err := paths.Resolve()
		must(t, err)
		must(t, fleetdb.OpenSharedState(ctx, resolved).Close())
		const openers = 8
		start := make(chan struct{})
		errs := make(chan error, openers)
		for range openers {
			go func() {
				<-start
				s, err := OpenContext(ctx)
				if err == nil {
					err = s.Close()
				}
				errs <- err
			}()
		}
		close(start)
		for range openers {
			if err := <-errs; err != nil {
				t.Fatalf("round %d: concurrent open: %v", round, err)
			}
		}
		s, err := OpenContext(ctx)
		must(t, err)
		assertSchemaVersion(t, s, SchemaVersion)
		killed, err := s.state.KilledAt(ctx)
		if closeErr := s.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || killed["race"] != 9 {
			t.Fatalf("round %d: adopted kill=%v,%v", round, killed, err)
		}
	}
}

func TestCacheV9AdoptionFailureLeavesV8(t *testing.T) {
	path := setStoreTestJail(t)
	ctx := context.Background()
	seedOlderCache(t, path, 8, "INSERT INTO hidden(id,engine,hidden_at) VALUES('keep','cc',77)")
	blocker := filepath.Join(t.TempDir(), "file")
	must(t, os.WriteFile(blocker, []byte("x"), 0o600))
	t.Setenv(paths.EnvStateDB, filepath.Join(blocker, "pfm.db"))
	if _, err := OpenContext(ctx); err == nil || !strings.Contains(err.Error(), "shared") {
		t.Fatalf("OpenContext error=%v", err)
	}
	db, err := sql.Open("sqlite", path)
	must(t, err)
	defer closeAndReport(t, db)
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 8 {
		t.Fatalf("after failed adoption version=%d,%v", version, err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM hidden WHERE id='keep'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy kill=%d,%v", count, err)
	}
}

// seedOlderCache leaves at path the cache a pfm of that schema version left:
// its migrations, then one statement's rows.
func seedOlderCache(t *testing.T, path string, version int, rows string) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlitedb.OpenStore(ctx, path)
	must(t, err)
	defer closeAndReport(t, db)
	for i, migration := range migrations[:version] {
		for _, statement := range []string{migration, fmt.Sprintf("PRAGMA user_version=%d", i+1)} {
			if _, err := db.ExecContext(ctx, statement); err != nil {
				t.Fatalf("v%d: %v", i+1, err)
			}
		}
	}
	if _, err := db.ExecContext(ctx, rows); err != nil {
		t.Fatalf("%s: %v", rows, err)
	}
}

func setStoreTestJail(t *testing.T) string {
	t.Helper()

	root := t.TempDir()
	testjail.DatabaseFiles(t, root)
	dbPath := filepath.Join(root, "state", "pfm-cache.db")
	t.Setenv("TMUX_TMPDIR", filepath.Join(root, "t"))
	t.Setenv(paths.EnvCacheDB, dbPath)
	// Pinned explicitly, not merely inherited from the jailed home: nothing in
	// this package may reach the real ~/.local/state/pfm/pfm.db, which the live fleet is
	// writing while these tests run.
	t.Setenv(paths.EnvStateDB, filepath.Join(root, "cc", "pfm.db"))
	t.Setenv(paths.EnvSIDDir, filepath.Join(root, "sid"))
	t.Setenv(paths.EnvClaudeRoots, filepath.Join(root, "claude"))
	t.Setenv(paths.EnvCodexHome, filepath.Join(root, "codex"))
	t.Setenv(paths.EnvTmuxDir, filepath.Join(root, "tmux"))
	t.Setenv(paths.EnvHome, filepath.Join(root, "home"))
	return dbPath
}

func assertSchemaVersion(t *testing.T, store *Store, want int) {
	t.Helper()

	got, err := store.UserVersion(context.Background())
	if err != nil {
		t.Fatalf("UserVersion() error = %v", err)
	}
	if got != want {
		t.Fatalf("UserVersion() = %d, want %d", got, want)
	}
}

func assertTables(t *testing.T, store *Store, want []string) {
	t.Helper()

	rows, err := store.db.Query(`
SELECT name
FROM sqlite_master
WHERE type='table' AND name NOT LIKE 'sqlite_%'
ORDER BY name`)
	if err != nil {
		t.Fatalf("query schema tables: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close rows: %v", err)
		}
	}()

	var got []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan schema table: %v", err)
		}
		got = append(got, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate schema tables: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("schema tables = %q, want %q", got, want)
	}
}

func assertPragmas(t *testing.T, store *Store) {
	t.Helper()

	var journalMode string
	if err := store.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var synchronous, busyTimeout, foreignKeys int
	if err := store.db.QueryRow("PRAGMA synchronous").Scan(&synchronous); err != nil {
		t.Fatalf("query synchronous: %v", err)
	}
	if synchronous != 1 {
		t.Fatalf("synchronous = %d, want 1 (NORMAL)", synchronous)
	}
	if err := store.db.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != 10000 {
		t.Fatalf("busy_timeout = %d, want 10000", busyTimeout)
	}
	if err := store.db.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
}
