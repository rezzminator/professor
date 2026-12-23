package store

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"os"
	"reflect"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const (
	helperProcessEnv = "PFM_STORE_HELPER"
	helperPrefixEnv  = "PFM_STORE_HELPER_PREFIX"
	helperReadyEnv   = "PFM_STORE_HELPER_READY"
	helperGateEnv    = "PFM_STORE_HELPER_GATE"
	helperWriteCount = 200
)

func TestPromptBaselineKillAutoUnkillsAfterTranscriptGrowth(t *testing.T) {
	database := openTestStore(t)
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	id := "clear-killed"
	if err := database.UpsertTranscript(ctx, Transcript{
		UUID: id, Path: "/claude/clear-killed.jsonl", PromptCount: 2,
	}); err != nil {
		t.Fatal(err)
	}
	baseline := int64(2)
	if err := database.Kill(ctx, Killed{
		ID: id, Engine: pfmengine.Claude, KilledAt: 10, BaselinePrompts: &baseline,
	}); err != nil {
		t.Fatal(err)
	}
	killed, found, err := database.Killed(ctx, id)
	if err != nil || !found || killed.BaselinePrompts == nil || *killed.BaselinePrompts != baseline {
		t.Fatalf("baseline kill = %#v found=%v error=%v", killed, found, err)
	}
	if err := database.UpsertTranscript(ctx, Transcript{
		UUID: id, Path: "/claude/clear-killed.jsonl", PromptCount: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if killed, found, err = database.Killed(ctx, id); err != nil || found {
		t.Fatalf("grown baseline kill = %#v found=%v error=%v", killed, found, err)
	}
	raw, err := database.state.KilledAt(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := raw[id]; found {
		t.Fatalf("expired baseline kill remains in shared state: %#v", raw)
	}
}

type killedRowFixture struct {
	id     string
	engine string
}

func (row killedRowFixture) Scan(dest ...any) error {
	*dest[0].(*string) = row.id
	*dest[1].(*string) = row.engine
	*dest[2].(*int64) = 1
	*dest[3].(*sql.NullInt64) = sql.NullInt64{}
	return nil
}

func TestDatabaseEngineEdgeRejectsUnknownWithAcceptedSet(t *testing.T) {
	_, err := scanKilled(killedRowFixture{id: "row-7", engine: "bogus"})
	if got, want := fmt.Sprint(
		err,
	), "pfm.db row row-7: unknown engine \"bogus\" (want cc/claude, cx/codex, ox/opencode)"; got != want {
		t.Fatalf("scanKilled(bogus) error = %q, want %q", got, want)
	}
}

func TestKilledChatsDeriveTheirEngineFromTheIndex(t *testing.T) {
	ctx := context.Background()
	for name, options := range map[string][]OpenOption{"read whole": nil, "cached rows": {WithRowCache()}} {
		t.Run(name, func(t *testing.T) {
			database := openTestStore(t, options...)
			t.Cleanup(func() { _ = database.Close() })
			for _, uuid := range []string{"claude", "both"} {
				if err := database.UpsertTranscript(ctx, Transcript{UUID: uuid, Path: "/t/" + uuid}); err != nil {
					t.Fatal(err)
				}
			}
			for id, root := range map[string]string{"codex": "codex-root", "both": "both"} {
				rollout := Rollout{ID: id, Path: "/r/" + id, LineageRoot: root}
				if err := database.UpsertRollout(ctx, rollout); err != nil {
					t.Fatal(err)
				}
			}
			if err := database.UpsertCxName(ctx, CxName{ID: "codex-named", ThreadName: "named"}); err != nil {
				t.Fatal(err)
			}
			if err := database.ReplaceOpenCodeSessions(ctx, []OpenCodeSession{{ID: "ses-opencode"}}); err != nil {
				t.Fatal(err)
			}
			want := map[string]pfmengine.ID{
				"claude": pfmengine.Claude, "both": pfmengine.Claude,
				"codex": pfmengine.Codex, "codex-root": pfmengine.Codex, "codex-named": pfmengine.Codex,
				"ses-opencode": pfmengine.OpenCode, "gone": "",
			}
			for id := range want {
				if err := database.Kill(ctx, Killed{ID: id, KilledAt: 1}); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := database.KilledChats(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got := make(map[string]pfmengine.ID, len(rows))
			for _, row := range rows {
				got[row.ID] = row.Engine
			}
			if !maps.Equal(got, want) {
				t.Fatalf("killed chats' engines = %v, want %v", got, want)
			}
			// The named thread has no rollout and "gone" no row at all.
			counts, err := database.Counts(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if counts.OrphanedKills != 2 {
				t.Fatalf("orphaned kills = %d, want 2", counts.OrphanedKills)
			}
		})
	}
}

func TestOpenCodeKillBecomesPrunableOnlyAfterMirrorRemoval(t *testing.T) {
	database := openTestStore(t)
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()
	const id = "ses-opencode-prunable"
	if err := database.ReplaceOpenCodeSessions(ctx, []OpenCodeSession{{ID: id, Title: "fixture"}}); err != nil {
		t.Fatal(err)
	}
	if err := database.Kill(ctx, Killed{ID: id, Engine: pfmengine.OpenCode, KilledAt: 1}); err != nil {
		t.Fatal(err)
	}
	if counts, err := database.Counts(ctx); err != nil || counts.OrphanedKills != 0 {
		t.Fatalf("mirrored OpenCode kill counts=%+v err=%v, want non-orphan", counts, err)
	}
	if err := database.ReplaceOpenCodeSessions(ctx, nil); err != nil {
		t.Fatal(err)
	}
	counts, err := database.Counts(ctx)
	if err != nil || counts.OrphanedKills != 1 {
		t.Fatalf("unmirrored OpenCode kill counts=%+v err=%v, want one orphan", counts, err)
	}
	orphans, err := database.OrphanedKills(ctx)
	if err != nil || len(orphans) != 1 || orphans[0].ID != id {
		t.Fatalf("OrphanedKills()=%#v err=%v, want %q", orphans, err, id)
	}
	deleted, err := database.DeleteOrphanedKills(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteOrphanedKills()=%d err=%v, want one deletion", deleted, err)
	}
	if _, found, err := database.Killed(ctx, id); err != nil || found {
		t.Fatalf("Killed(%q) found=%t err=%v after prune, want absent", id, found, err)
	}
}

func TestOrphanedKillsListMatchesCountsAndPrunes(t *testing.T) {
	database := openTestStore(t)
	t.Cleanup(func() { _ = database.Close() })
	ctx := context.Background()

	if err := database.UpsertTranscript(ctx, Transcript{
		UUID: "live-cc",
		Path: "/jail/live-cc.jsonl",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertRollout(ctx, Rollout{
		ID:          "live-cx",
		Path:        "/jail/live-cx.jsonl",
		LineageRoot: "lineage-root",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpsertCxName(ctx, CxName{
		ID:         "named-only-cx",
		ThreadName: "named",
	}); err != nil {
		t.Fatal(err)
	}
	live := []Killed{
		{ID: "live-cc", Engine: "cc", KilledAt: 1},
		{ID: "live-cx", Engine: "cx", KilledAt: 2},
		{ID: "lineage-root", Engine: "cx", KilledAt: 3},
	}
	orphaned := []Killed{
		{ID: "dead-cc", Engine: "cc", KilledAt: 4},
		{ID: "dead-cx", Engine: "cx", KilledAt: 5},
		{ID: "named-only-cx", Engine: "cx", KilledAt: 6},
	}
	for _, killed := range append(append([]Killed(nil), live...), orphaned...) {
		if err := database.Kill(ctx, killed); err != nil {
			t.Fatalf("Kill(%s) error = %v", killed.ID, err)
		}
	}

	counts, err := database.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	orphans, err := database.OrphanedKills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != counts.OrphanedKills {
		t.Fatalf(
			"OrphanedKills() = %d rows, Counts().OrphanedKills = %d; want the same predicate",
			len(orphans),
			counts.OrphanedKills,
		)
	}
	got := make([]string, 0, len(orphans))
	for _, orphan := range orphans {
		got = append(got, orphan.ID)
	}
	want := []string{"dead-cc", "dead-cx", "named-only-cx"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OrphanedKills() ids = %v, want %v", got, want)
	}

	// The per-id door applies the same predicate to one kill: a kill the index
	// holds, by transcript, rollout or lineage root, stays; an orphan goes once.
	for _, single := range []struct {
		id   string
		want bool
	}{
		{"live-cc", false},
		{"live-cx", false},
		{"lineage-root", false},
		{"dead-cc", true},
		{"dead-cc", false},
	} {
		removed, err := database.DeleteOrphanedKill(ctx, single.id)
		if err != nil || removed != single.want {
			t.Fatalf("DeleteOrphanedKill(%s) = %t, %v; want %t, nil", single.id, removed, err, single.want)
		}
	}
	if removed, err := database.DeleteOrphanedKill(ctx, ""); removed ||
		err == nil || err.Error() != "delete orphaned kill: empty chat id" {
		t.Fatalf("DeleteOrphanedKill(\"\") = %t, %v; want false, the empty-id refusal", removed, err)
	}

	deleted, err := database.DeleteOrphanedKills(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != len(want)-1 {
		t.Fatalf("DeleteOrphanedKills() = %d, want %d: dead-cc went by the per-id door", deleted, len(want)-1)
	}
	remaining, err := database.KilledChats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	survivors := make([]string, 0, len(remaining))
	for _, killed := range remaining {
		survivors = append(survivors, killed.ID)
	}
	wantSurvivors := []string{"lineage-root", "live-cc", "live-cx"}
	if !reflect.DeepEqual(survivors, wantSurvivors) {
		t.Fatalf("KilledChats() after prune = %v, want %v", survivors, wantSurvivors)
	}

	counts, err = database.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts.OrphanedKills != 0 {
		t.Fatalf("Counts().OrphanedKills after prune = %d, want 0", counts.OrphanedKills)
	}
	deleted, err = database.DeleteOrphanedKills(ctx)
	if err != nil || deleted != 0 {
		t.Fatalf("second DeleteOrphanedKills() = %d, %v; want 0, nil", deleted, err)
	}
}

func TestKilledWriteHelperProcess(t *testing.T) {
	if os.Getenv(helperProcessEnv) != "1" {
		t.Skip("helper process only")
	}
	if os.Getenv(paths.EnvCacheDB) == "" {
		t.Fatal("helper process has no PFM_CACHE_DB jail")
	}

	store := openFileTestStore(t)
	defer func() {
		if err := store.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	}()
	ready := os.Getenv(helperReadyEnv)
	gate := os.Getenv(helperGateEnv)
	if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
		t.Fatalf("write ready marker: %v", err)
	}

	waitForPaths(t, gate)
	ctx := testwait.Context(t)

	prefix := os.Getenv(helperPrefixEnv)
	engine := pfmengine.Claude
	if prefix == "b" {
		engine = pfmengine.Codex
	}
	for index := 0; index < helperWriteCount; index++ {
		baseline := int64(index)
		if err := store.Kill(ctx, Killed{
			ID:              fmt.Sprintf("%s-%03d", prefix, index),
			Engine:          engine,
			KilledAt:        int64(index + 1),
			BaselinePrompts: &baseline,
		}); err != nil {
			t.Fatalf("Kill(%s, %d) error = %v", prefix, index, err)
		}
	}
}

func waitForPaths(t *testing.T, filePaths ...string) {
	t.Helper()
	testwait.Until(t, "the marker files to appear", func() (bool, string) {
		for _, filePath := range filePaths {
			if _, err := os.Stat(filePath); err != nil {
				return false, err.Error()
			}
		}
		return true, ""
	})
}
