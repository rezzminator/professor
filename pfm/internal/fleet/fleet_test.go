package fleet

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// One look answers for a chat as it was at the Enter, a second question about it
// included; a chat its index rows do not hold is no answer, never a rescan.
func TestLookRowsAnswersOneLook(t *testing.T) {
	ctx := context.Background()
	jail := newLookFleet(t)
	look, err := StartLook(ctx, jail.database, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer look.Wait()
	kinds := func(id string) []compose.Kind {
		rows, err := look.Rows(ctx, pfmengine.Claude, id)
		if err != nil {
			t.Fatal(err)
		}
		var found []compose.Kind
		for index := range rows {
			if rows[index].ID == id {
				found = append(found, rows[index].Kind)
			}
		}
		return found
	}
	want := []compose.Kind{compose.ResumeClaude}
	if got := kinds(lookChat); !slices.Equal(got, want) {
		t.Fatalf("picked chat's rows = %v, want %v", got, want)
	}
	jail.seat(lookChat)
	if got := kinds(lookChat); !slices.Equal(got, want) {
		t.Fatalf("picked chat's rows, asked again = %v, want %v", got, want)
	}
	codex, err := look.Rows(ctx, pfmengine.Codex, lookChat)
	if err != nil {
		t.Fatal(err)
	}
	if codex != nil {
		t.Fatalf("a Codex read of %s answered %d rows of the Claude read", lookChat, len(codex))
	}
	if got := kinds(lookSibling); got != nil {
		t.Fatalf("unindexed chat's rows = %v, want none", got)
	}
}
