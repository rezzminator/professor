package chat

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A chat the user opened by typing opencode in a Herdr pane has no seat: every
// door reaches it through the window that is proved to show it, says so when
// one may show it and does not tell, and leaves it dead when none can. One whose
// foreground is no longer OpenCode is refused before anything is typed.
func TestHandStartedOpenCodeChatAnswersEveryDoor(t *testing.T) {
	const dead = `"LABBER" matched no live chat; its newest match is dead: thread id ses_labber (socket none, name "LABBER")`
	shows := func(agent, title string) func(map[string]any) {
		return func(pane map[string]any) { pane["agent"], pane["terminal_title"] = agent, title }
	}
	labber := shows("opencode", "OC | LABBER")
	for _, tc := range []struct {
		name, title string
		target      string // the chat asked for, LABBER unless said
		wantID      string // its session, ses_labber unless said
		screen      string // the window's transcript
		listed      string // the session chat ls lists as live in the window
		unproved    string // every door's refusal: the window does not tell its chats apart
		pane        func(map[string]any)
		process     string
		refusal     string
		wantPane    string // "" is a dead chat
		wantDetail  string
		wantErr     string
		wantStatus  string // the state, or the status's error
		engine      string // the call's required engine
		claudeNewer bool   // a newer dead Claude chat bears the same name
		unlisted    bool   // Herdr lists one more pane without its identity
		wantName    string // the resolved chat's name, LABBER unless said
	}{
		{
			name: "shown", listed: "ses_labber", pane: labber, process: "opencode",
			wantPane: "w6:p3", wantStatus: headless.StateBlocked,
		},
		{
			name: "asked for OpenCode past a newer dead Claude chat", listed: "ses_labber", pane: labber, process: "opencode",
			engine: "ox", claudeNewer: true, wantPane: "w6:p3", wantStatus: headless.StateBlocked,
		},
		{
			name: "any engine past a newer dead Claude chat", listed: "ses_labber", pane: labber, process: "opencode",
			claudeNewer: true, wantPane: "w6:p3", wantStatus: headless.StateBlocked,
		},
		{
			name: "asked for Claude past its dead chat", listed: "ses_labber", pane: labber, process: "opencode",
			engine: "cc", claudeNewer: true, wantStatus: headless.StateBlocked,
			wantDetail: `"LABBER" matched no live chat; its newest match is dead: thread id ` +
				`11111111-2222-4333-8444-555555555555 (socket none, name "LABBER")`,
		},
		{
			name: "asked for Claude", listed: "ses_labber", pane: labber, process: "opencode",
			engine: "cc", wantStatus: headless.StateBlocked,
		},
		{
			name: "a pane listed without identity", listed: "ses_lab", pane: shows("opencode", "OC | LAB"), unlisted: true,
			wantErr: `resolve roster name "LABBER": look for the Herdr window of LABBER: ` +
				`tab panes: incomplete PaneInfo for "w6:p9"`,
			wantStatus: `look for the Herdr window of LABBER: tab panes: incomplete PaneInfo for "w6:p9"`,
		},
		{name: "another chat shown", listed: "ses_lab", pane: shows("opencode", "OC | LAB"), wantDetail: dead, wantStatus: headless.StateDead},
		{name: "a shell left with the title", pane: shows("", "OC | LABBER"), wantDetail: dead, wantStatus: headless.StateDead},
		{
			name: "a title two chats share, told by the screen", listed: "ses_labber", title: "LABBER", pane: labber, process: "opencode",
			target: "ses_labber", screen: "\n  ┃  file the red cards\n",
			wantPane: "w6:p3", wantStatus: headless.StateBlocked,
		},
		{
			name: "a title two chats share, the other's screen", listed: "ses_lab", title: "LABBER", pane: labber, process: "opencode",
			target: "ses_labber", screen: "\n  ┃  file the blue cards\n",
			wantDetail: strings.Replace(dead, `"LABBER"`, `"ses_labber"`, 1), wantStatus: headless.StateDead,
		},
		{
			name: "a title two chats share, a screen of neither", title: "LABBER", pane: labber, process: "opencode",
			target: "ses_labber", screen: "\n  ┃  hello\n",
			unproved: `OpenCode chat "LABBER" may be live in Herdr pane w6:p3, but that window reads "OC | LABBER", ` +
				"which fits 2 chats, and its screen does not tell them apart. " +
				"Give the chat its own name in that window (/rename), then use that name",
		},
		{
			name: "no title yet, told by the screen", listed: "ses_new_b", pane: shows("opencode", "OpenCode"), process: "opencode",
			target: "ses_new_b", wantID: "ses_new_b", screen: "\n  ┃  sweep the attic\n",
			wantPane: "w6:p3", wantStatus: headless.StateBlocked,
			wantName: "New session - 2026-01-02T03:05:05.678Z",
		},
		{
			name: "no title yet, the home screen", pane: shows("opencode", "OpenCode"), process: "opencode",
			target: "ses_new_b", wantDetail: `"ses_new_b" matched no live chat; its newest match is dead: ` +
				`thread id ses_new_b (socket none, name "New session - 2026-01-02T03:05:05.678Z")`, wantStatus: headless.StateDead,
		},
		{
			name: "OpenCode ended since", listed: "ses_labber", pane: labber, process: "zsh",
			wantPane: "w6:p3", wantStatus: "read Herdr endpoint {socket} pane w6:p3: read LABBER Herdr state: " +
				"herdr pane w6:p3 ownership unproved: no durable owner\n" +
				"prove OpenCode window w6:p3: OpenCode is not in its foreground",
		},
		{name: "no Herdr server", refusal: "no server", wantDetail: dead, wantStatus: headless.StateDead},
		{
			name: "windows unreadable", refusal: "server_unavailable",
			wantErr: `resolve roster name "LABBER": look for the Herdr window of LABBER: list tab panes: ` +
				"herdr refused pane.list pfm-seat: server_unavailable: fixture refusal",
			wantStatus: "look for the Herdr window of LABBER: list tab panes: " +
				"herdr refused pane.list pfm-seat: server_unavailable: fixture refusal",
		},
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
			if tc.claudeNewer {
				transcripts := filepath.Join(os.Getenv(paths.EnvClaudeRoots), "project")
				if err := os.MkdirAll(transcripts, 0o700); err != nil {
					t.Fatal(err)
				}
				const id = "11111111-2222-4333-8444-555555555555"
				if err := os.WriteFile(filepath.Join(transcripts, id+".jsonl"), []byte(
					`{"type":"user","sessionId":"`+id+`","cwd":"/work","timestamp":"2030-01-01T00:00:00Z",`+
						`"message":{"role":"user","content":"hello"}}`+"\n"+
						`{"type":"custom-title","customTitle":"LABBER","sessionId":"`+id+`"}`+"\n",
				), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.refusal == "no server" {
				socket += ".gone"
			}
			t.Setenv("HERDR_SOCKET_PATH", socket)

			ctx := context.Background()
			name, id := cmp.Or(tc.target, "LABBER"), cmp.Or(tc.wantID, "ses_labber")
			target, code, detail, err := NameResolver{}.ResolveName(ctx, name, tc.engine)
			want, wantCode, wantErr, wantStatus := pfmcall.Target{}, pfmcall.CodeUnknown, tc.wantErr, tc.wantStatus
			if tc.wantPane != "" {
				want, wantCode = pfmcall.Target{
					Backend: "herdr", SocketPath: socket, Pane: tc.wantPane, HerdrWorkspace: "w6",
					Engine: "ox", Name: cmp.Or(tc.wantName, "LABBER"), ID: id,
				}, 0
			}
			if tc.unproved != "" {
				wantErr, wantStatus = `resolve roster name "`+name+`": `+tc.unproved, tc.unproved
			}
			if wantErr != "" {
				wantCode = pfmcall.CodeUndelivered
			}
			if target != want || code != wantCode || detail != tc.wantDetail || errText(err) != wantErr {
				t.Errorf("ResolveName = %+v, %d, %q, %v; want %+v, %d, %q, %q",
					target, code, detail, err, want, wantCode, tc.wantDetail, wantErr)
			}

			// A name the chat already bears outlasts its window's title.
			if tc.name == "shown" {
				values, err := paths.Resolve()
				if err != nil {
					t.Fatal(err)
				}
				named, err := handStartedOpenCode(
					ctx,
					values,
					headless.Chat{Engine: pfmengine.OpenCode, ID: id, Name: "Desk"},
				)
				if err != nil || named.Name != "Desk" || named.Pane != tc.wantPane {
					t.Errorf("a named chat in a window = %+v, %v, want Desk in %s", named, err, tc.wantPane)
				}
			}

			status, err := Status(ctx, nil, StatusRequest{Target: name}, io.Discard)
			if got := status.State + errText(err); got != strings.ReplaceAll(wantStatus, "{socket}", socket) {
				t.Errorf("Status = %q, want %q", got, wantStatus)
			}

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
			run, err := newHerdrIndicatorRun(&machine, io.Discard, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			scan, scanErr := run.provider.scan(ctx)
			if err := errors.Join(scanErr, run.held.Close()); err != nil {
				t.Fatal(err)
			}
			for _, row := range scan.Rows {
				if row.PaneID == "w6:p3" {
					t.Errorf("the painter's fleet read holds the window: %+v", row)
				}
			}
			if tc.unproved == "" && (tc.wantPane == "" || tc.process != "opencode") {
				return
			}

			captured, err := Capture(ctx, nil, name, 1)
			if want := "  ctrl+p commands\n"; tc.unproved == "" && captured.Text != want ||
				errText(err) != tc.unproved {
				t.Errorf("Capture = %q, %v; want %q or refusal %q", captured.Text, err, want, tc.unproved)
			}
			keyed, err := PressKeys(ctx, nil, name, KeysRequest{Keys: []string{"Escape"}})
			if keyed.Landed != (tc.unproved == "") || errText(err) != tc.unproved {
				t.Errorf("PressKeys = %+v, %v; want refusal %q", keyed, err, tc.unproved)
			}
			opened, err := OpenDetachedID(ctx, id, io.Discard, nil)
			if opened.Pane != tc.wantPane || errText(err) != tc.unproved {
				t.Errorf("OpenDetachedID = %+v, %v; want pane %q, refusal %q", opened, err, tc.wantPane, tc.unproved)
			}
			if tc.unproved != "" {
				return
			}
			chat, err := Target(ctx, name, nil)
			if err != nil {
				t.Fatal(err)
			}
			var refused strings.Builder
			wantEnd := "pfm chat end: OpenCode chat " + chat.Name +
				" runs in Herdr pane w6:p3, a window pfm did not start: end it there\n"
			if code := EndResolved(ctx, chat, io.Discard, &refused, nil); code != 1 || refused.String() != wantEnd {
				t.Errorf("EndResolved = %d, %q; want 1, %q", code, refused.String(), wantEnd)
			}
		})
	}
}
