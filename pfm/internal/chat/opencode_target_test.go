package chat

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func liveOpenCodeRow() compose.Row {
	return compose.Row{
		Kind:        compose.LiveOpenCode,
		ID:          "ses_live",
		Name:        "P:OPENCODE",
		Socket:      "ox-1789813424-3207648-22387",
		SessionName: "ox-1789813424-3207648-22387",
		PaneID:      "%0",
		CWD:         "/work/api",
	}
}

// Every handle a human or an agent types for a live OpenCode chat resolves:
// its name, its session id, and its socket. Before LiveOpenCode existed each
// of these answered `no chat named …` about a TUI answering keystrokes.
func TestLiveOpenCodeSeatResolvesByNameIDAndSocket(t *testing.T) {
	row := liveOpenCodeRow()
	rows := []compose.Row{row}
	for _, handle := range []string{row.Name, row.ID, row.Socket} {
		found, ok, err := Match(rows, handle)
		if err != nil || !ok {
			t.Fatalf("Match(%q) = ok %v, err %v", handle, ok, err)
		}
		if found.ID != row.ID || found.Socket != row.Socket || found.Pane != "%0" {
			t.Fatalf("Match(%q) = %+v, want the live seat's address", handle, found)
		}
		if !found.Live {
			t.Fatalf("Match(%q).Live = false — a running OpenCode TUI is a live chat", handle)
		}
		if found.Engine != pfmengine.OpenCode {
			t.Fatalf("Match(%q).Engine = %q, want ox", handle, found.Engine)
		}
	}
}

// liveSeats is the filter the sender's name lookup runs first; an addressable
// OpenCode row must survive it.
func TestLiveSeatsKeepsALiveOpenCodeRow(t *testing.T) {
	rows := []compose.Row{
		liveOpenCodeRow(),
		{Kind: compose.ResumeOpenCode, ID: "ses_cold", Name: "cold", Socket: "", PaneID: ""},
	}
	if seats := liveSeats(rows); len(seats) != 1 || seats[0].ID != "ses_live" {
		t.Fatalf("liveSeats = %#v, want only the running seat", seats)
	}
}
