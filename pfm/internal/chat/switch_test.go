package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestSwitchFocusesTheChatWhereItSits: a switch shows a live Herdr chat to a
// caller on its server by focus where it sits, never moving it into the
// caller's pane nor closing that pane; a hidden chat is unhidden first; a
// caller elsewhere is told where the chat lives; `pfm chat new --switch`
// switches to the chat its launch started, or words the launch's failure as
// one line. Typed by its exact session or seat id, a live chat with a name of
// its own is switched to without the fleet scan (the typed rows break the
// scan's cache, so a row that reaches the scan answers its failure); a name, a
// chat not proved live and a seat with no name reach the scan.
func TestSwitchFocusesTheChatWhereItSits(t *testing.T) {
	const located = "INTEGRATION lives in Herdr pane w6:p3 ({socket})"
	const focused = `agent.focus {"target":"w6:p3"}`
	const scanFailed = "pfm chat switch: inspect cache database {cache}: stat {cache}: not a directory\n"
	for _, tc := range []struct {
		name, typed                string
		hidden, elsewhere, launch  bool
		dead, unnamed              bool
		focusRefusal, launchStderr string
		launchCode, wantCode       int
		wantStdout, wantStderr     string
		wantMutations              []string
	}{
		{
			name:       "live on the caller's server",
			wantStdout: "switched to INTEGRATION\t" + located + "\n", wantMutations: []string{focused},
		},
		{
			name: "hidden", hidden: true,
			wantStdout: "switched to INTEGRATION\t" + located + "\n", wantMutations: []string{focused},
		},
		{
			name: "caller outside Herdr", elsewhere: true,
			wantStdout: "opened INTEGRATION detached\t" + located + "\n",
		},
		{
			name: "focus refused", focusRefusal: "focus_refused", wantCode: 1,
			wantStderr: "pfm chat switch: INTEGRATION is open but not focused (" + located +
				"): focus Herdr pane w6:p3: herdr refused agent.focus pfm-seat: focus_refused: fixture refusal\n",
			wantMutations: []string{focused},
		},
		{
			name: "started by chat new", launch: true,
			wantStdout: "switched to INTEGRATION\t" + located + "\n", wantMutations: []string{focused},
		},
		{
			name: "chat new failed", launch: true, launchCode: 2,
			launchStderr: "pfm chat new: --cache must be 1h or 5m\n", wantCode: 2,
			wantStderr: "pfm chat switch: pfm chat new: --cache must be 1h or 5m\n",
		},
		{
			name: "typed by its session id", typed: "6fafd8a7-5059-4288-bf58-23e60c5fdb88",
			wantStdout: "switched to INTEGRATION\t" + located + "\n", wantMutations: []string{focused},
		},
		{name: "typed by its seat id", typed: "restore-seat", wantCode: 2, wantStderr: scanFailed},
		{name: "typed by its name", typed: "INTEGRATION", wantCode: 2, wantStderr: scanFailed},
		{
			name: "typed by the id of a chat not live", typed: "6fafd8a7-5059-4288-bf58-23e60c5fdb88", dead: true,
			wantCode: 2, wantStderr: scanFailed,
		},
		{
			name: "typed by the id of a seat with no name", typed: "6fafd8a7-5059-4288-bf58-23e60c5fdb88", unnamed: true,
			wantCode: 2, wantStderr: scanFailed,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testjail.Fleet(t)
			var mutations []string
			socket := nativeChatSocket(t, func(req nativeChatRequest) (any, string) {
				if value, code, ok := nativeChatProof(req, "w6:p3"); ok {
					return value, code
				}
				params, err := json.Marshal(req.Params)
				if err != nil {
					t.Errorf("encode %s params: %v", req.Method, err)
				}
				mutations = append(mutations, req.Method+" "+string(params))
				if req.Method != "agent.focus" {
					return nil, "unexpected_method"
				}
				if tc.focusRefusal != "" {
					return nil, tc.focusRefusal
				}
				return map[string]any{
					"type":  "agent_info",
					"agent": map[string]any{"pane_id": "w6:p3", "focused": true},
				}, ""
			})
			runtime, db, seat := nativeChatSeat(t, socket, "live")
			if tc.unnamed {
				seat.Name = ""
			}
			seat = nativeChatHost(t, db, seat, !tc.dead)
			if tc.elsewhere {
				t.Setenv("HERDR_ENV", "")
				t.Setenv("HERDR_SOCKET_PATH", "")
				t.Setenv("HERDR_PANE_ID", "")
			} else {
				t.Setenv("HERDR_ENV", "1")
				t.Setenv("HERDR_SOCKET_PATH", socket)
				t.Setenv("HERDR_PANE_ID", "w6:p5")
				nativeChatCallerHostsChat(t, db, socket, "w6:p5")
			}
			t.Setenv("TMUX", "")
			killed := switchKilled(t, seat.SessionID, tc.hidden)
			ctx := context.Background()
			var stdout, stderr bytes.Buffer
			var code int
			cache := ""
			switch {
			case tc.typed != "":
				blocker := filepath.Join(t.TempDir(), "blocker")
				if err := os.WriteFile(blocker, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				cache = filepath.Join(blocker, "cache.db")
				t.Setenv(paths.EnvCacheDB, cache)
				code = SwitchTo(ctx, tc.typed, &stdout, &stderr, &runtime)
			case tc.launch:
				launch, launchOut, launchErr := HoldForSwitch(true, &stdout, &stderr)
				fmt.Fprint(launchOut, "cc\tINTEGRATION\therdr\tstarting\n")
				fmt.Fprint(launchErr, tc.launchStderr)
				if tc.launchCode == 0 {
					launch.Seat = seat
				}
				code = launch.Finish(ctx, tc.launchCode, &runtime)
			default:
				target := headless.Chat{
					ID: seat.SessionID, SeatID: seat.SeatID, Engine: pfmengine.Claude, Backend: "herdr",
					Name: seat.Name, Socket: socket, Pane: seat.HerdrPane, Live: !tc.hidden,
				}
				var held bytes.Buffer
				line, err := Switch(ctx, target, &held, &runtime)
				code = switchAnswer(line, err, &held, &stdout, &stderr)
			}
			wantStdout := strings.ReplaceAll(tc.wantStdout, "{socket}", socket)
			wantStderr := strings.NewReplacer("{socket}", socket, "{cache}", cache).Replace(tc.wantStderr)
			if code != tc.wantCode || stdout.String() != wantStdout || stderr.String() != wantStderr ||
				strings.Join(mutations, "\n") != strings.Join(tc.wantMutations, "\n") {
				t.Fatalf("code=%d stdout=%q stderr=%q mutations=%q\nwant code=%d stdout=%q stderr=%q mutations=%q",
					code, stdout.String(), stderr.String(), mutations,
					tc.wantCode, wantStdout, wantStderr, tc.wantMutations)
			}
			if stillKilled := killed(); stillKilled {
				t.Fatalf("chat %s is still hidden after the switch (hidden before: %v)", seat.SessionID, tc.hidden)
			}
		})
	}
}

// switchKilled hides id in the jail's store when hidden, proving the kill
// landed, and returns a read of whether id is hidden now.
func switchKilled(t *testing.T, id string, hidden bool) func() bool {
	t.Helper()
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	read := func() bool {
		_, found, err := database.Killed(context.Background(), id)
		if err != nil {
			t.Fatalf("read the kill of %s: %v", id, err)
		}
		return found
	}
	if hidden {
		if err := database.Kill(context.Background(), store.Killed{ID: id, KilledAt: 1796200000}); err != nil {
			t.Fatal(err)
		}
		if !read() {
			t.Fatalf("the kill of %s did not land", id)
		}
	}
	return read
}
