package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/sqlitedb"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The screens codex-cli 0.180.0 and OpenCode 1.18.18 hold a fresh chat at.
const (
	codexHooksScreen = "  Hooks need review\n  1 hook is new or changed.\n" +
		"  Hooks can run outside the sandbox after you trust them.\n\n› 1. Review hooks\n" +
		"  2. Trust all and continue\n  3. Continue without trusting (hooks won't run)\n\n  enter confirm · esc skip\n"
	codexTrustScreen = "  Folder access\n  /work\n\n  Trust this folder? Codex can read, edit, and run files here, " +
		"subject to your permission settings.\n\n› 1. Trust and continue\n  2. Back to Agent Command Center\n\n" +
		"  enter continue · esc back · ^c quit\n"
	codexReadyScreen = "╭──────────────╮\n│ ✨ Update available! 0.177.4 -> 0.180.0 │\n╰──────────────╯\n" +
		"  >_ OpenAI Codex (v0.177.4)\n\n› Ask Codex to do anything\n\n  ? for shortcuts\n"
	openCodeBox = "  ┃\n  ┃  \n  ┃\n  ┃  Build · Big Pickle OpenCode\n  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀\n" +
		"  tab agents  ctrl+p commands\n"
	openCodeProviderScreen = "      Connect a provider            esc\n\n      Search\n\n      Popular\n" + openCodeBox
)

// TestNativeBirthAwaitNamesWhatHoldsTheStart: escape chat-birth/await, an --await that sat out its whole
// timeout at "starting" on a chat held at a dialog, and on every OpenCode chat, answered or not.
func TestNativeBirthAwaitNamesWhatHoldsTheStart(t *testing.T) {
	const (
		timeout = 60 * time.Second
		asked   = `INSERT INTO message VALUES('m1','ses_new',1,1,'{"role":"user"}');` +
			`INSERT INTO part VALUES('p1','m1','ses_new',1,1,'{"type":"text","text":"hello"}');`
		held     = "pfm chat new: native await: the chat cannot start: INTEGRATION is alive in pane w6:p9 ({socket}), held at "
		open     = "; open it with `pfm chat open 'seat:{seat}'` and "
		untyped  = "; pfm left it unanswered"
		timedOut = "pfm chat new: native await: the chat did not answer in time: "
	)
	signIn, err := os.ReadFile("testdata/codex-sign-in.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		engine  pfmengine.ID
		screens []string // one per look, the last one staying
		store   string
		code    int
		stdout  string
		last    string // stderr's last line
		whole   bool   // the await spent its whole timeout
	}{
		{
			name: "Codex signed out", engine: pfmengine.Codex, screens: []string{string(signIn)}, code: 6,
			last: held + "Codex's sign-in screen" + open + "sign in there" + untyped,
		},
		{
			name: "Codex hooks unreviewed", engine: pfmengine.Codex, screens: []string{codexHooksScreen}, code: 6,
			last: held + "Codex's hooks review" + open + "decide there whether to trust the hooks" + untyped,
		},
		{
			name: "Codex folder untrusted", engine: pfmengine.Codex, screens: []string{codexTrustScreen}, code: 6,
			last: held + "Codex's folder-trust dialog" + open + "decide there whether to trust the folder" + untyped,
		},
		{
			name: "a Codex dialog pfm does not know", engine: pfmengine.Codex,
			screens: []string{"  Pick a colour\n› 1. Red\n  2. Blue\n  enter continue · esc back\n"}, code: 6,
			last: held + `an unnamed Codex dialog ("› 1. Red")` + open + "answer the dialog there" + untyped,
		},
		{
			name: "OpenCode without a provider", engine: pfmengine.OpenCode, screens: []string{openCodeProviderScreen}, code: 6,
			last: held + "OpenCode's provider sign-in" + open + "connect a provider there" + untyped,
		},
		{
			name: "a dialog gone by the next look", engine: pfmengine.Codex, code: 5, whole: true,
			screens: []string{codexHooksScreen, codexReadyScreen},
			last: timedOut + "its transcript never showed the prompt; it was last idle; its screen showed: " +
				"│ ✨ Update available! 0.177.4 -> 0.180.0 │ | >_ OpenAI Codex (v0.177.4) | " +
				"› Ask Codex to do anything | ? for shortcuts",
		},
		{
			name: "a bare screen", engine: pfmengine.Codex, screens: []string{""}, code: 5, whole: true,
			last: timedOut + "its transcript never showed the prompt; it was last idle; its screen showed: nothing",
		},
		{
			name: "OpenCode answered", engine: pfmengine.OpenCode, screens: []string{openCodeBox}, stdout: "pong\n",
			store: asked + `INSERT INTO message VALUES('m2','ses_new',2,2,'{"role":"assistant","finish":"stop"}');` +
				`INSERT INTO part VALUES('p2','m2','ses_new',2,2,'{"type":"text","text":"pong"}');`,
		},
		{
			name: "OpenCode at work behind a dialog", engine: pfmengine.OpenCode, code: 5, whole: true,
			screens: []string{openCodeProviderScreen},
			store:   asked + `INSERT INTO message VALUES('m2','ses_new',2,2,'{"role":"assistant"}');`,
			last: timedOut + "it was last idle; its screen showed: Connect a provider            esc | Search | Popular | " +
				"┃  Build · Big Pickle OpenCode | tab agents  ctrl+p commands | (OpenCode: menu open)",
		},
		{
			name: "OpenCode refused by its provider", engine: pfmengine.OpenCode, screens: []string{openCodeBox}, code: 1,
			store: asked + `INSERT INTO message VALUES('m2','ses_new',2,2,` +
				`'{"role":"assistant","error":{"name":"ProviderAuthError","data":{"message":"no key"}}}');`,
			last: "pfm chat new: native turn: ProviderAuthError",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(testjail.Fleet(t), "opencode")
			t.Setenv(paths.EnvOpenCodeRoot, root)
			store, err := sqlitedb.OpenStore(context.Background(), index.OpenCodeStorePath(root))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			if _, err := store.Exec(
				`CREATE TABLE project(id,worktree);` +
					`CREATE TABLE session(id TEXT,project_id TEXT,parent_id TEXT,title TEXT,directory TEXT,` +
					`time_created INT,time_updated INT,time_archived INT);` +
					`CREATE TABLE message(id,session_id,time_created INT,time_updated INT,data TEXT);` +
					`CREATE TABLE part(id,message_id,session_id,time_created INT,time_updated INT,data TEXT);` +
					`INSERT INTO session VALUES('ses_new','p',NULL,'New session','/work',1,1,NULL);` + tc.store,
			); err != nil {
				t.Fatal(err)
			}
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			binary := filepath.Join(values.Home, "native-engine")
			if err := testjail.WriteExecutableNeverRun(binary, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			looks := 0
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				switch req.Method {
				case "ping":
					return map[string]any{"type": "pong", "protocol": 22, "version": "fixture"}, ""
				case "pane.get":
					var pane string
					_ = json.Unmarshal(req.Params["pane_id"], &pane)
					return testjail.HerdrPaneInfo(pane), ""
				case "pane.list":
					return map[string]any{
						"type": "pane_list", "panes": []any{testjail.HerdrPaneInfo("w6:p9")["pane"]},
					}, ""
				case "pane.process_info":
					return map[string]any{"type": "pane_process_info", "process_info": map[string]any{
						"pane_id": "w6:p9", "shell_pid": 41,
						"foreground_processes": []any{map[string]any{"pid": os.Getpid()}},
					}}, ""
				case "agent.get":
					return map[string]any{"agent": map[string]any{"pane_id": "w6:p9", "agent_status": "idle"}}, ""
				case "pane.read":
					screen := tc.screens[min(looks, len(tc.screens)-1)]
					if string(req.Params["format"]) != `"ansi"` {
						looks++
					}
					return map[string]any{"type": "pane_read", "read": map[string]any{
						"pane_id": "w6:p9", "workspace_id": "w6", "text": screen, "truncated": false,
						"format": req.Params["format"],
					}}, ""
				case "layout.apply":
					db := fleetdb.OpenSharedState(context.Background(), values)
					seats, err := db.Seats(context.Background())
					if err != nil || len(seats) != 1 {
						t.Errorf("birth seats=%v err=%v", seats, err)
						return nil, "fixture_seats"
					}
					seat := nativeChatHost(t, db, seats[0], true)
					seat.HerdrTerminalID = "fixture-w6:p9"
					if tc.engine == pfmengine.OpenCode {
						seat.SessionID = "ses_new" // OpenCode's start report binds the seat to its own session
					}
					if err := db.PutSeat(context.Background(), seat); err != nil {
						t.Error(err)
					}
					if err := db.Close(); err != nil {
						t.Error(err)
					}
					return map[string]any{"layout": map[string]any{
						"workspace_id": "w6", "root": map[string]any{"type": "pane", "pane_id": "w6:p9"},
					}}, ""
				}
				return nil, "unexpected_method"
			})
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_SOCKET_PATH", socket)
			t.Setenv("HERDR_PANE_ID", "w6:p3")
			t.Setenv("TMUX", "")

			start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			fake := clock.NewFake(start)
			var stdout, stderr bytes.Buffer
			var born fleetdb.Seat
			var code int
			testwait.Drive(t, "native birth to return", fake, func() {
				born, code = BirthHerdr(
					testwait.Context(t),
					spawn.BackendChoice{
						Backend: "herdr", HerdrSocket: socket, HerdrPane: "w6:p3", HerdrWorkspace: "w6",
						Places: func(context.Context) (*place.Fleet, error) { return &place.Fleet{}, nil },
					},
					action.HeadlessPlan{Engine: tc.engine, SeatRun: &fleetdb.SeatRun{Binary: binary, CWD: values.Home}},
					&config.Runtime{Paths: values}, "INTEGRATION", "hello", true, false, &stdout, &stderr,
					headless.AwaitOptions{Clock: fake, Timeout: timeout},
				)
			})
			last := ""
			if code != 0 {
				lines := strings.Split(strings.TrimRight(stderr.String(), "\n"), "\n")
				last = lines[len(lines)-1]
			}
			want := strings.NewReplacer("{socket}", socket, "{seat}", born.SeatID).Replace(tc.last)
			if code != tc.code || stdout.String() != tc.stdout || last != want {
				t.Errorf(
					"await = exit %d, stdout %q, stderr's last line\n%q\nwant exit %d, stdout %q\n%q\nall stderr:\n%s",
					code,
					stdout.String(),
					last,
					tc.code,
					tc.stdout,
					want,
					stderr.String(),
				)
			}
			if waited := fake.Now().Sub(start); (waited >= timeout) != tc.whole {
				t.Errorf("the await gave up after %s of %s, whole timeout wanted: %t", waited, timeout, tc.whole)
			}
		})
	}
}
