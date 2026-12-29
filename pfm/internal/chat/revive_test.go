package chat

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// A killed row is not live to the verbs, the same answer the roster gives.
func TestFromRowHonoursKilled(t *testing.T) {
	row := compose.Row{
		Kind:   compose.LiveClaude,
		ID:     "c6666666-6666-4666-8666-666666666666",
		Socket: "cc-1",
		PaneID: "%1",
	}
	if !headless.FromRow(row).Live {
		t.Fatal("a live row is not live")
	}
	row.Killed = true
	if headless.FromRow(row).Live {
		t.Fatal("a killed row is live to the verbs, while the roster calls it dead")
	}
}
