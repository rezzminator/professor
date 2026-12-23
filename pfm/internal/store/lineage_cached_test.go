package store

import (
	"strings"
	"testing"
)

// TestCodexLineageFollowsEveryWrite: a conversation asked for again is the one
// the table holds now, through a cached Store and one that reads whole.
func TestCodexLineageFollowsEveryWrite(t *testing.T) {
	for _, test := range []struct {
		name    string
		options []OpenOption
	}{
		{"cached rows", []OpenOption{WithRowCache()}},
		{"rows read whole", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, ctx := openTestStore(t, test.options...), t.Context()
			for _, step := range []struct{ write, parent, asked, want string }{
				{"root", "", "root", "root: root"},
				{"fork", "root", "root", "root: fork root"},
				{"again", "fork", "again", "root: again fork root"},
				{"again", "", "root", "root: fork root"},
			} {
				if err := store.UpsertRollout(ctx, Rollout{
					ID: step.write, Path: "/fixture/" + step.write, ParentThread: step.parent, UserThread: true,
				}); err != nil {
					t.Fatal(err)
				}
				for range 2 {
					lineage, found, err := store.CodexLineage(ctx, step.asked)
					if err != nil || !found {
						t.Fatalf("CodexLineage(%q) found=%t err=%v", step.asked, found, err)
					}
					if got := lineage.RootID + ": " + strings.Join(lineage.MemberIDs, " "); got != step.want {
						t.Fatalf(
							"after writing %q under %q: conversation = %q, want %q",
							step.write,
							step.parent,
							got,
							step.want,
						)
					}
				}
			}
		})
	}
}
