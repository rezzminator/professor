package chatrouter

import (
	"context"
	"slices"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// ledger opens pfm's kill ledger as the picker reads it, holding one Codex conversation of two rollouts.
func ledger(t *testing.T) *store.Store {
	t.Helper()
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	rollouts := []store.Rollout{{ID: "root"}, {ID: "member", ParentThread: "root"}}
	for index := range rollouts {
		rollout := rollouts[index]
		rollout.Path, rollout.UserThread, rollout.MTimeNS = "/cx/"+rollout.ID+".jsonl", true, int64(index+1)
		if err := database.UpsertRollout(context.Background(), rollout); err != nil {
			t.Fatal(err)
		}
	}
	return database
}

// killedIn is which of ids the ledger holds killed.
func killedIn(t *testing.T, database *store.Store, ids ...string) []string {
	t.Helper()
	held := []string{}
	for _, id := range ids {
		_, found, err := database.Killed(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if found {
			held = append(held, id)
		}
	}
	return held
}

// A kill and an unkill crosschat takes are written to pfm's ledger, a Codex one under its lineage's root; a kill
// that stands in the ledger alone is lifted though crosschat holds none.
func TestKillsAndUnkillsReachPfmsLedger(t *testing.T) {
	ctx := context.Background()
	on := func(session string) FakeAnswer {
		return FakeAnswer{
			JSON: map[string]any{"chat_id": "c1", "session_id": session, "engine": "codex", "state": "idle"},
		}
	}
	for _, test := range []struct {
		name, session, seeded, outcome string
		unkill                         bool
		want                           []string
	}{
		{name: "kill", session: "s-1", outcome: "stopped", want: []string{"s-1"}},
		{name: "kill of a lineage member", session: "member", outcome: "stopped", want: []string{"root"}},
		{name: "kill of a chat with no session yet", session: "pending:x", outcome: "stopped", want: []string{}},
		{name: "unkill", session: "s-1", seeded: "s-1", outcome: "restored", unkill: true, want: []string{}},
		{name: "unkill of a lineage member", session: "member", seeded: "root", outcome: "restored", unkill: true, want: []string{}},
		{name: "unkill of a kill only pfm holds", session: "s-1", seeded: "s-1", outcome: "none", unkill: true, want: []string{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, _ := over(t, &pfmconfig.Runtime{}, on(test.session), done(test.outcome))
			database := ledger(t)
			if test.seeded != "" {
				if err := database.Kill(ctx, store.Killed{ID: test.seeded, KilledAt: 5}); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			if test.unkill {
				_, err = verbs.Unkill(ctx, "w1")
			} else {
				_, err = verbs.Kill(ctx, "w1")
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := killedIn(t, database, "s-1", "root", "member", "pending:x"); !slices.Equal(got, test.want) {
				t.Errorf("ledger holds %q, want %q", got, test.want)
			}
		})
	}
}

// A kill made straight in crosschat is imported once the chat has ended, under the root of its lineage.
func TestImportKillsBringsOverWhatCrosschatHoldsKilled(t *testing.T) {
	row := func(session, state string, killedAt int64) map[string]any {
		return map[string]any{"session_id": session, "state": state, "killed_at": killedAt}
	}
	verbs, fake := over(t, &pfmconfig.Runtime{}, FakeAnswer{JSON: map[string]any{"chats": []any{
		row("s-1", "ended", 7_000), row("member", "ended", 8_000), row("running", "idle", 9_000),
		row("shown", "ended", 0), row("pending:x", "ended", 9_000),
	}}})
	database := ledger(t)
	if err := verbs.ImportKills(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	got := killedIn(t, database, "s-1", "root", "member", "running", "shown", "pending:x")
	if want := []string{"s-1", "root"}; !slices.Equal(got, want) {
		t.Errorf("ledger holds %q, want %q", got, want)
	}
	held, _, err := database.Killed(context.Background(), "s-1")
	if err != nil || held.KilledAt != 7 {
		t.Errorf("killed at %d (%v), want 7", held.KilledAt, err)
	}
	if want := []string{`ls {"json":true,"killed":true,"uncapped":true}`}; !slices.Equal(asked(t, fake), want) {
		t.Errorf("asked %q, want %q", asked(t, fake), want)
	}
}
