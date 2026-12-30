package store

import (
	"context"
	"maps"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestKilledChatsDeriveTheirEngineFromTheIndex(t *testing.T) {
	ctx := context.Background()
	for name, options := range map[string][]OpenOption{"read whole": nil, "cached rows": {WithRowCache()}} {
		t.Run(name, func(t *testing.T) {
			database := openTestStore(t, options...)
			t.Cleanup(func() { _ = database.Close() })
			for _, uuid := range []string{"claude", "both"} {
				must(t, database.UpsertTranscript(ctx, Transcript{UUID: uuid, Path: "/t/" + uuid}))
			}
			for id, root := range map[string]string{"codex": "codex-root", "both": "both"} {
				rollout := Rollout{ID: id, Path: "/r/" + id, LineageRoot: root}
				must(t, database.UpsertRollout(ctx, rollout))
			}
			must(t, database.UpsertCxName(ctx, CxName{ID: "codex-named", ThreadName: "named"}))
			must(t, database.ReplaceOpenCodeSessions(ctx, []OpenCodeSession{{ID: "ses-opencode"}}))
			must(t, database.UpsertOMPSessions(ctx, []OMPSession{{ID: "omp-chat", Path: "/s/omp"}}))
			want := map[string]pfmengine.ID{
				"claude": pfmengine.Claude, "both": pfmengine.Claude,
				"codex": pfmengine.Codex, "codex-root": pfmengine.Codex, "codex-named": pfmengine.Codex,
				"ses-opencode": pfmengine.OpenCode, "omp-chat": pfmengine.OMP, "gone": "",
			}
			for id := range want {
				must(t, database.Kill(ctx, Killed{ID: id, KilledAt: 1}))
			}
			rows, err := database.KilledChats(ctx)
			must(t, err)
			got := make(map[string]pfmengine.ID, len(rows))
			for _, row := range rows {
				got[row.ID] = row.Engine
			}
			if !maps.Equal(got, want) {
				t.Fatalf("killed chats' engines = %v, want %v", got, want)
			}
			// The named thread has no rollout and "gone" no row at all.
			counts, err := database.Counts(ctx)
			must(t, err)
			if counts.OrphanedKills != 2 {
				t.Fatalf("orphaned kills = %d, want 2", counts.OrphanedKills)
			}
		})
	}
}
