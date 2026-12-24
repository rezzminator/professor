package chat

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// A dead native chat opened from the picker after its resume walk launches
// under the walk's account and cache, the seat retired as the chat opens; an
// open with no walk keeps the account the chat itself resumes on. An Enter's
// look answers for the chat: the index is not opened again.
func TestOpenNativeDeadRowResumesUnderTheWalksChoice(t *testing.T) {
	for _, tc := range []struct{ walked, never, looked bool }{
		{true, false, false}, {false, false, false}, {false, true, false}, {true, false, true},
	} {
		walked, never := tc.walked, tc.never
		t.Run(fmt.Sprintf("walked=%t never prompted=%t looked=%t", walked, never, tc.looked), func(t *testing.T) {
			root := testjail.Fleet(t)
			socket := filepath.Join(testjail.ShortRoot(t), "gone", "herdr-api.sock")
			runtime, db, seat := nativeChatSeat(t, socket, "lost")
			loaded, err := config.LoadRuntime("")
			if err != nil {
				t.Fatal(err)
			}
			runtime.Config = loaded.Config
			birth, other := filepath.Join(root, "cc-1"), filepath.Join(root, "cc-2")
			for _, dir := range []string{birth, other} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			runtime.Config.Accounts = []config.Account{{ID: 1, ConfigDir: birth}, {ID: 2, ConfigDir: other}}
			if err := db.WriteSeatRun(seat.SeatID, fleetdb.SeatRun{
				Binary: "/fixture/claude", Env: []string{"CLAUDE_CONFIG_DIR=" + birth},
				Args: []string{"--resume", seat.SessionID}, CWD: runtime.Paths.Home,
			}); err != nil {
				t.Fatal(err)
			}
			if !never { // a chat never prompted has no transcript: Claude Code writes none before the first turn
				seedClaudeChat(t, root, seat.SessionID)
			}
			for _, name := range []string{"HERDR_ENV", "HERDR_SOCKET_PATH", "HERDR_PANE_ID", "TMUX"} {
				t.Setenv(name, "")
			}
			fake := &fakeOpenTmux{alive: map[string]bool{}}
			stubOpenExecutor(t, fake)
			t.Cleanup(launchnotice.Replace(strings.NewReader("\n"), false))
			ctx := context.Background()
			row := nativeRow(seat)
			row.Account = 2
			ctx = WithResumeChoice(ctx, walked)
			if tc.looked {
				if _, err := Rows(ctx, io.Discard, &runtime); err != nil {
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
				look, err := fleet.StartLook(ctx, database, &runtime, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				defer look.Wait()
				ctx, _ = WithLook(ctx, look, &runtime)
				t.Setenv(paths.EnvCacheDB, t.TempDir())
			}
			var stdout, stderr bytes.Buffer
			code := OpenRow(ctx, row, 2, true, "", &stdout, &stderr, &runtime)
			if code != 0 || len(fake.created) != 1 {
				t.Fatalf("code=%d created=%+v stderr=%q", code, fake.created, stderr.String())
			}
			run := fake.created[0].Run
			// Unwalked, the chat resumes on its recipe's account at its own cache.
			want := "CLAUDE_CONFIG_DIR='" + birth + "' CACHE_LIVE_CONTROL_MAIN_TTL='5m' "
			if walked {
				want = "CLAUDE_CONFIG_DIR='" + other + "' CACHE_LIVE_CONTROL_MAIN_TTL='1h' "
			}
			if !strings.Contains(run, want) {
				t.Fatalf("run %q, want it to launch with %q", run, want)
			}
			launch := "'--resume' '" + seat.SessionID + "'"
			if never {
				launch = "'--session-id' '" + seat.SessionID + "'"
			}
			if !strings.Contains(run, launch) || strings.Contains(run, "'--resume' '"+seat.SessionID+"'") == never {
				t.Fatalf("run %q, want it to carry %s", run, launch)
			}
			stored, found, err := db.Seat(ctx, seat.SeatID)
			if err != nil || found {
				t.Fatalf("replaced seat %+v found=%t err=%v, want it retired", stored, found, err)
			}
		})
	}
}
