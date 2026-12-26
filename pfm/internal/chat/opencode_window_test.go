package chat

import (
	"cmp"
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A chat the user opened by typing opencode in a Herdr pane has no seat: chat ls
// lists it live in the window that is proved to show it and dead when none can,
// the tab painter's read leaves the window out, and pfm refuses to end it.
func TestHandStartedOpenCodeChatIsListedAndNeverEnded(t *testing.T) {
	shows := func(agent, title string) func(map[string]any) {
		return func(pane map[string]any) { pane["agent"], pane["terminal_title"] = agent, title }
	}
	labber := shows("opencode", "OC | LABBER")
	for _, tc := range []struct {
		name, title string
		target      string // the chat asked for, LABBER unless said
		screen      string // the window's transcript
		listed      string // the session chat ls lists as live in the window
		pane        func(map[string]any)
		process     string
		refusal     string
		unlisted    bool // Herdr lists one more pane without its identity
		refused     bool // the listed window is OpenCode's: pfm will not end it
	}{
		{name: "shown", listed: "ses_labber", pane: labber, process: "opencode", refused: true},
		{name: "a pane listed without identity", listed: "ses_lab", pane: shows("opencode", "OC | LAB"), unlisted: true},
		{name: "another chat shown", listed: "ses_lab", pane: shows("opencode", "OC | LAB")},
		{name: "a shell left with the title", pane: shows("", "OC | LABBER")},
		{
			name: "a title two chats share, told by the screen", listed: "ses_labber", title: "LABBER",
			pane: labber, process: "opencode", target: "ses_labber",
			screen: "\n  ┃  file the red cards\n", refused: true,
		},
		{
			name: "a title two chats share, the other's screen", listed: "ses_lab", title: "LABBER",
			pane: labber, process: "opencode", target: "ses_labber", screen: "\n  ┃  file the blue cards\n",
		},
		{
			name: "a title two chats share, a screen of neither", title: "LABBER", pane: labber, process: "opencode",
			target: "ses_labber", screen: "\n  ┃  hello\n",
		},
		{
			name: "no title yet, told by the screen", listed: "ses_new_b", pane: shows("opencode", "OpenCode"),
			process: "opencode", target: "ses_new_b", screen: "\n  ┃  sweep the attic\n", refused: true,
		},
		{name: "no title yet, the home screen", pane: shows("opencode", "OpenCode"), process: "opencode", target: "ses_new_b"},
		{name: "OpenCode ended since", listed: "ses_labber", pane: labber, process: "zsh"},
		{name: "no Herdr server", refusal: "no server"},
		{name: "windows unreadable", refusal: "server_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(testjail.Fleet(t), "opencode")
			t.Setenv(paths.EnvOpenCodeRoot, root)
			other := tc.title
			if other == "" {
				other = "LAB"
			}
			db, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			if _, err := db.Exec(
				`CREATE TABLE project(id,worktree);`+
					`CREATE TABLE session(id TEXT,project_id TEXT,parent_id TEXT,title TEXT,directory TEXT,`+
					`time_created INT,time_updated INT,time_archived INT);`+
					`CREATE TABLE message(id,session_id,time_created INT,time_updated INT,data TEXT);`+
					`CREATE TABLE part(id,message_id,session_id,time_created INT,time_updated INT,data TEXT);`+
					`INSERT INTO session VALUES('ses_labber','p',NULL,'LABBER','/work',1,5,NULL),`+
					`('ses_lab','p',NULL,?,'/work',1,4,NULL),`+
					`('ses_new_a','p',NULL,'New session - 2026-01-02T03:04:05.678Z','/work',1,3,NULL),`+
					`('ses_new_b','p',NULL,'New session - 2026-01-02T03:05:05.678Z','/work',1,2,NULL);`+
					`INSERT INTO message SELECT 'm-'||id,id,1,1,'{"role":"user"}' FROM session;`+
					`INSERT INTO part SELECT 'h-'||id,'m-'||id,id,1,1,'{"type":"text","text":"hello"}' FROM session;`+
					`INSERT INTO part VALUES`+
					`('red','m-ses_labber','ses_labber',1,1,'{"type":"text","text":"file the red cards"}'),`+
					`('blue','m-ses_lab','ses_lab',1,1,'{"type":"text","text":"file the blue cards"}'),`+
					`('attic','m-ses_new_b','ses_new_b',1,1,'{"type":"text","text":"sweep the attic"}');`, other,
			); err != nil {
				t.Fatal(err)
			}
			socket := nativeChatSocket(t, func(request nativeChatRequest) (any, string) {
				switch request.Method {
				case "pane.list":
					if tc.refusal != "" {
						return nil, tc.refusal
					}
					pane := testjail.HerdrPaneInfo("w6:p3")["pane"].(map[string]any)
					tc.pane(pane)
					foreign := testjail.HerdrPaneInfo("w6:p1")["pane"].(map[string]any)
					panes := []any{foreign, pane}
					if tc.unlisted {
						panes = append(panes, map[string]any{"pane_id": "w6:p9"})
					}
					return map[string]any{"type": "pane_list", "panes": panes}, ""
				case "pane.read":
					return map[string]any{"type": "pane_read", "read": map[string]any{
						"pane_id":   "w6:p3",
						"truncated": false,
						"format":    request.Params["format"],
						"text":      tc.screen + "\n┃\n┃\n┃\n┃  Build · Fixture Model\n╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n  ctrl+p commands",
					}}, ""
				case "pane.send_keys":
					return map[string]any{"type": "ok"}, ""
				case "pane.process_info":
					return map[string]any{"type": "pane_process_info", "process_info": map[string]any{
						"pane_id":   "w6:p3",
						"shell_pid": 41,
						"foreground_processes": []any{
							map[string]any{"pid": 42, "name": tc.process, "argv0": tc.process},
						},
					}}, ""
				}
				return map[string]any{"agent": map[string]any{"pane_id": "w6:p3", "agent_status": "blocked"}}, ""
			})
			if tc.refusal == "no server" {
				socket += ".gone"
			}
			t.Setenv("HERDR_SOCKET_PATH", socket)

			ctx := context.Background()
			live, err := List(ctx, nil, ListRequest{LiveOnly: true}, io.Discard)
			listed := ""
			for _, row := range live.Rows {
				listed += row.ID + " " + row.PaneID
			}
			if tc.listed != "" {
				tc.listed += " w6:p3"
			}
			if err != nil || listed != tc.listed {
				t.Errorf("live chats = %q, %v; want %q", listed, err, tc.listed)
			}
			// The tab painter reads these windows itself: a row here would paint one twice.
			machine, err := pfmconfig.RuntimeOrDefault(nil)
			if err != nil {
				t.Fatal(err)
			}
			database, err := store.Open(store.WithWarningWriter(io.Discard))
			if err != nil {
				t.Fatal(err)
			}
			scan, scanErr := painterScan(ctx, database, io.Discard, &machine)
			if err := errors.Join(scanErr, database.Close()); err != nil {
				t.Fatal(err)
			}
			for _, row := range scan.Rows {
				if row.PaneID == "w6:p3" {
					t.Errorf("the painter's fleet read holds the window: %+v", row)
				}
			}
			if !tc.refused {
				return
			}
			chat, err := Target(ctx, cmp.Or(tc.target, "LABBER"), nil)
			if err != nil {
				t.Fatal(err)
			}
			wantEnd := "OpenCode chat " + chat.Name +
				" runs in Herdr pane w6:p3, a window pfm did not start: end it there"
			if err := ScheduleHerdrEnd(ctx, chat, machine); errText(err) != wantEnd {
				t.Errorf("ScheduleHerdrEnd = %v, want %q", err, wantEnd)
			}
		})
	}
}
