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
