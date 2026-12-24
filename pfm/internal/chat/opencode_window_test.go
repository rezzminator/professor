package chat

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A chat the user opened by typing opencode in a Herdr pane has no seat: call
// and status reach it through the window whose title names it, and a window
// that does not name it alone leaves it dead. One whose foreground is no longer
// OpenCode is refused by the proof before anything is typed.
func TestHandStartedOpenCodeChatAnswersCallAndStatus(t *testing.T) {
	const dead = `"LABBER" matched no live chat; its newest match is dead: thread id ses_labber (socket none, name "LABBER")`
	shows := func(agent, title string) func(map[string]any) {
		return func(pane map[string]any) { pane["agent"], pane["terminal_title"] = agent, title }
	}
	labber := shows("opencode", "OC | LABBER")
	for _, tc := range []struct {
		name, title string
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
	}{
		{
			name: "shown", pane: labber, process: "opencode",
			wantPane: "w6:p3", wantStatus: headless.StateBlocked,
		},
		{
			name: "asked for OpenCode past a newer dead Claude chat", pane: labber, process: "opencode",
			engine: "ox", claudeNewer: true, wantPane: "w6:p3", wantStatus: headless.StateDead,
		},
		{
			name: "any engine past a newer dead Claude chat", pane: labber, process: "opencode",
			claudeNewer: true, wantPane: "w6:p3", wantStatus: headless.StateDead,
		},
		{
			name: "asked for Claude past its dead chat", pane: labber, process: "opencode",
			engine: "cc", claudeNewer: true, wantStatus: headless.StateDead,
			wantDetail: `"LABBER" matched no live chat; its newest match is dead: thread id ` +
				`11111111-2222-4333-8444-555555555555 (socket none, name "LABBER")`,
		},
		{
			name: "asked for Claude", pane: labber, process: "opencode",
			engine: "cc", wantStatus: headless.StateBlocked,
		},
		{
			name: "a pane listed without identity", pane: shows("opencode", "OC | LAB"), unlisted: true,
			wantErr: `resolve roster name "LABBER": look for the Herdr window of LABBER: ` +
				`tab panes: incomplete PaneInfo for "w6:p9"`,
			wantStatus: `look for the Herdr window of LABBER: tab panes: incomplete PaneInfo for "w6:p9"`,
		},
		{name: "another chat shown", pane: shows("opencode", "OC | LAB"), wantDetail: dead, wantStatus: headless.StateDead},
		{name: "a shell left with the title", pane: shows("", "OC | LABBER"), wantDetail: dead, wantStatus: headless.StateDead},
		{name: "a title two chats share", title: "LABBER", pane: labber, wantDetail: dead, wantStatus: headless.StateDead},
		{
			name: "OpenCode ended since", pane: labber, process: "zsh",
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
					`('ses_lab','p',NULL,?,'/work',1,4,NULL);`, other,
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

			target, code, detail, err := NameResolver{}.ResolveName(context.Background(), "LABBER", tc.engine)
			want, wantCode := pfmcall.Target{}, pfmcall.CodeUnknown
			if tc.wantPane != "" {
				want, wantCode = pfmcall.Target{
					Backend: "herdr", SocketPath: socket, Pane: tc.wantPane, HerdrWorkspace: "w6",
					Engine: "ox", Name: "LABBER", ID: "ses_labber",
				}, 0
			}
			if tc.wantErr != "" {
				wantCode = pfmcall.CodeUndelivered
			}
			if target != want || code != wantCode || detail != tc.wantDetail || errText(err) != tc.wantErr {
				t.Errorf("ResolveName = %+v, %d, %q, %v; want %+v, %d, %q, %q",
					target, code, detail, err, want, wantCode, tc.wantDetail, tc.wantErr)
			}

			status, err := Status(context.Background(), nil, StatusRequest{Target: "LABBER"}, io.Discard)
			if got := status.State + errText(err); got != strings.ReplaceAll(tc.wantStatus, "{socket}", socket) {
				t.Errorf("Status = %q, want %q", got, tc.wantStatus)
			}
		})
	}
}
