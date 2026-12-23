package fleet

import (
	"cmp"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	fleetindex "github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

const (
	lookChat    = "a1111111-1111-4111-8111-111111111111"
	lookEarlier = "b2222222-2222-4222-8222-222222222222"
	lookSibling = "c3333333-3333-4333-8333-333333333333"
	lookCodex   = "d4444444-4444-4444-8444-444444444444"
)

// lookFleet is an indexed jail: a stored Claude chat, the segment it was
// continued from, and a stored Codex chat; then one sibling chat no pass has
// indexed yet, which only a full scan would add.
type lookFleet struct {
	t        *testing.T
	values   paths.Values
	database *store.Store
}

func (jail lookFleet) write(path, body string) {
	jail.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		jail.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		jail.t.Fatal(err)
	}
}

func (jail lookFleet) transcript(project, id string) string {
	return filepath.Join(jail.values.Roots[pfmengine.Claude][0], project, id+".jsonl")
}

func (jail lookFleet) rollout() string {
	return filepath.Join(jail.values.FirstRoot(pfmengine.Codex), "sessions", "2026", "01", "02",
		"rollout-2026-01-02T03-04-05-"+lookCodex+".jsonl")
}

const lookPrompt = `{"type":"user","cwd":"/work/project","message":{"content":"first"}}` + "\n"

func newLookFleet(t *testing.T) lookFleet {
	t.Helper()
	testjail.Fleet(t)
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	jail := lookFleet{t: t, values: values, database: database}
	jail.write(jail.transcript("project", lookChat), lookPrompt)
	jail.write(jail.transcript("project", lookEarlier),
		lookPrompt+`{"type":"continued-in","continuedInSessionId":"`+lookChat+`"}`+"\n")
	jail.write(
		jail.rollout(),
		`{"type":"session_meta","payload":{"id":"`+lookCodex+`","session_id":"`+lookCodex+
			`","cwd":"/work/project","thread_source":"user"}}`+"\n"+
			`{"type":"event_msg","payload":{"type":"user_message","message":"first"}}`+"\n",
	)
	indexer, err := fleetindex.NewWithRoots(database, values, values.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := indexer.Run(context.Background(), fleetindex.Options{}); err != nil {
		t.Fatal(err)
	}
	jail.write(jail.transcript("sibling", lookSibling), lookPrompt)
	return jail
}

// seat records a live Herdr seat of session, on a socket nothing listens on:
// Herdr cannot be read, so the seat is never proved gone.
func (jail lookFleet) seat(session string) {
	jail.t.Helper()
	ctx := context.Background()
	socket := filepath.Join(jail.values.Home, "herdr.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		jail.t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		jail.t.Fatal(err)
	}
	state := fleetdb.OpenSharedState(ctx, jail.values)
	defer func() {
		if err := state.Close(); err != nil {
			jail.t.Error(err)
		}
	}()
	engine := pfmengine.Claude
	if session == lookCodex {
		engine = pfmengine.Codex
	}
	if err := state.PutSeat(ctx, fleetdb.Seat{
		SeatID: "seat", SessionID: session, Engine: string(engine), Backend: "herdr", State: "live",
		HerdrSocket: socket, HerdrPane: "w1:p1",
	}); err != nil {
		jail.t.Fatal(err)
	}
}

// A picked row is read again before its open: one still stored resumes, one
// that went live since attaches, one killed since says so. Its own index rows
// answer alone, reread where their files changed; a chat not found open that
// way is judged by a full scan.
func TestLookRowReadsThePickedChatAsItIsNow(t *testing.T) {
	for _, test := range []struct {
		name     string
		id       string // lookChat unless set
		since    func(jail lookFleet)
		want     compose.Kind
		killed   bool
		gone     bool
		prompt   string // the last prompt the row shows, "first" unless set
		fullScan bool
	}{
		{name: "still stored", want: compose.ResumeClaude},
		{name: "went live", since: func(jail lookFleet) { jail.seat(lookChat) }, want: compose.LiveClaude},
		{
			// The seat's row keeps its launch id, so the picked one is gone from the fleet.
			name: "live under the segment it was continued from", gone: true, fullScan: true,
			since: func(jail lookFleet) { jail.seat(lookEarlier) },
		},
		{name: "another chat went live", since: func(jail lookFleet) { jail.seat(lookSibling) }, want: compose.ResumeClaude},
		{
			name: "killed", want: compose.ResumeClaude, killed: true, fullScan: true,
			since: func(jail lookFleet) {
				if err := jail.database.Kill(context.Background(), store.Killed{ID: lookChat, KilledAt: 1}); err != nil {
					jail.t.Fatal(err)
				}
			},
		},
		{
			name: "its file grew", want: compose.ResumeClaude, prompt: "second",
			since: func(jail lookFleet) {
				jail.write(jail.transcript("project", lookChat), lookPrompt+strings.ReplaceAll(lookPrompt, "first", "second"))
			},
		},
		{
			name: "its file was rewritten at the same size", want: compose.ResumeClaude, prompt: "other",
			since: func(jail lookFleet) {
				path, later := jail.transcript("project", lookChat), time.Now().Add(time.Hour)
				jail.write(path, strings.ReplaceAll(lookPrompt, "first", "other"))
				if err := os.Chtimes(path, later, later); err != nil {
					jail.t.Fatal(err)
				}
			},
		},
		{
			// The chat it moved into is one only a full scan finds.
			name: "continued in a session never indexed", gone: true, fullScan: true,
			since: func(jail lookFleet) {
				jail.write(jail.transcript("project", lookChat),
					lookPrompt+`{"type":"continued-in","continuedInSessionId":"`+lookSibling+`"}`+"\n")
			},
		},
		{
			name: "copied to another project", want: compose.ResumeClaude, fullScan: true,
			since: func(jail lookFleet) { jail.write(jail.transcript("copy", lookChat), lookPrompt) },
		},
		{
			name: "deleted", gone: true, fullScan: true,
			since: func(jail lookFleet) {
				if err := os.Remove(jail.transcript("project", lookChat)); err != nil {
					jail.t.Fatal(err)
				}
			},
		},
		{name: "never indexed", id: lookSibling, want: compose.ResumeClaude, fullScan: true},
		{name: "a stored Codex chat", id: lookCodex, want: compose.ResumeCodex},
		{
			name: "a Codex chat's file is gone", id: lookCodex, gone: true, fullScan: true,
			since: func(jail lookFleet) {
				if err := os.Remove(jail.rollout()); err != nil {
					jail.t.Fatal(err)
				}
			},
		},
		{
			name: "a Codex chat went live", id: lookCodex, want: compose.LiveCodex,
			since: func(jail lookFleet) { jail.seat(lookCodex) },
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			jail := newLookFleet(t)
			if test.since != nil {
				test.since(jail)
			}
			id, kind := lookChat, compose.ResumeClaude
			if test.id != "" {
				id = test.id
			}
			if id == lookCodex {
				kind = compose.ResumeCodex
			}
			look, err := StartLook(ctx, jail.database, nil, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			defer look.Wait()
			row, found, err := look.Row(ctx, kind, id)
			if err != nil {
				t.Fatal(err)
			}
			if found == test.gone || row.Kind != test.want && !test.gone || row.Killed != test.killed {
				t.Errorf(
					"row = %+v found %t; want kind %v killed %t gone %t",
					row,
					found,
					test.want,
					test.killed,
					test.gone,
				)
			}
			prompt := cmp.Or(test.prompt, "first")
			if !test.gone && test.id == "" && row.LastPrompt != prompt {
				t.Errorf("last prompt = %q, want %q", row.LastPrompt, prompt)
			}
			_, scanned, err := jail.database.Transcript(ctx, lookSibling)
			if err != nil {
				t.Fatal(err)
			}
			if scanned != test.fullScan {
				t.Errorf("full scan ran = %t, want %t", scanned, test.fullScan)
			}
		})
	}
}
