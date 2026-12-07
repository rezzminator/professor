package chat

import (
	"bytes"
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestClearSchedulesSeenClearsTheChatAndNoOther pins the one clearing door: the
// named chat's unseen flag goes, a neighbour's stays, and markSchedulesSeen
// reaches the same clear without reporting.
func TestClearSchedulesSeenClearsTheChatAndNoOther(t *testing.T) {
	ctx := context.Background()
	values := paths.Values{StateDB: filepath.Join(t.TempDir(), "pfm.db")}
	state := fleetdb.OpenSharedState(ctx, values)
	base := time.Unix(1_800_000_000, 0)
	for _, session := range []string{"s-1", "s-2", "s-3"} {
		id, err := state.CreateSchedule(ctx, fleetdb.Schedule{
			SessionID: session, Engine: "claude", Label: "worker", Prompt: "check", Interval: time.Hour, Created: base,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := state.MarkScheduleFired(ctx, id, base.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	unseen := func() map[string]bool {
		t.Helper()
		got, err := state.UnseenScheduleSessionIDs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if want := map[string]bool{"s-1": true, "s-2": true, "s-3": true}; !reflect.DeepEqual(unseen(), want) {
		t.Fatalf("setup unseen = %v, want %v", unseen(), want)
	}
	if err := ClearSchedulesSeen(ctx, values, &compose.Row{ID: "s-1"}); err != nil {
		t.Fatalf("ClearSchedulesSeen: %v", err)
	}
	var stderr bytes.Buffer
	markSchedulesSeen(ctx, values, &compose.Row{ID: "s-2"}, &stderr)
	if want := map[string]bool{"s-3": true}; !reflect.DeepEqual(unseen(), want) || stderr.Len() != 0 {
		t.Fatalf(
			"after clearing s-1 and s-2: unseen = %v stderr = %q, want %v and no output",
			unseen(),
			stderr.String(),
			want,
		)
	}
	if err := ClearSchedulesSeen(ctx, values, &compose.Row{}); err != nil {
		t.Fatalf("row with no id: %v", err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
}
