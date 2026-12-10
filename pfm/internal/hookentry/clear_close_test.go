package hookentry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const (
	clearCloseSuccessor = "22222222-2222-4222-8222-222222222222"
	clearCloseCleared   = "b4431d75-7834-4afa-b42b-218031bbf11a"
)

// clearCloseFixture writes a config dir whose history.jsonl holds the cleared
// session's typed prompt at typedAt, points CLAUDE_CONFIG_DIR at it, and
// writes the successor transcript; it returns the transcript's path.
func clearCloseFixture(t *testing.T, root, typed string, typedAt time.Time, transcript string) string {
	t.Helper()
	configDir := filepath.Join(root, "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	history := `{"display":"` + typed + `","pastedContents":{},"timestamp":` +
		strconv.FormatInt(typedAt.UnixMilli(), 10) + `,"project":"/work/project","sessionId":"` +
		clearCloseCleared + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(configDir, "history.jsonl"), []byte(history), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	path := filepath.Join(root, "claude", clearCloseSuccessor+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// clearCloseDerived is a successor transcript naming the cleared session.
const clearCloseDerived = `{"type":"derived-from","v":1,"sessionId":"` + clearCloseSuccessor +
	`","sessions":[{"type":"claude_code_session","id":"` + clearCloseCleared + `","via":"clear"}]}` + "\n"

// TestClearNameHandsATypedClearCloseToTheFinisher: a successor starting just
// after a `/clear e` starts the detached clear-close finisher with its id and
// transcript; a plain /clear or an old /clear e starts nothing, a failed start
// is one stderr line, and the successor is named either way.
func TestClearNameHandsATypedClearCloseToTheFinisher(t *testing.T) {
	for _, tc := range []struct {
		name       string
		typed      string
		age        time.Duration
		startErr   error
		wantStart  bool
		wantStderr string
	}{
		{name: "a fresh clear e starts the finisher", typed: "/clear e", wantStart: true},
		{name: "a clear e at the edge of the window starts it", typed: "/clear e", age: clearCloseRecent, wantStart: true},
		{name: "a plain clear starts nothing", typed: "/clear"},
		{name: "an old clear e starts nothing", typed: "/clear e", age: clearCloseRecent + time.Millisecond},
		{
			name: "a failed start is one line", typed: "/clear d", startErr: errors.New("no pfm binary"), wantStart: true,
			wantStderr: "pfm internal clear-name: successor " + clearCloseSuccessor +
				": /clear e not checked (fail-open): no pfm binary\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, root := memoryClearName(t)
			now := time.UnixMilli(1796324028550)
			testwait.ProcessClock(t, clock.NewFake(now))
			path := clearCloseFixture(t, root, tc.typed, now.Add(-tc.age), clearCloseDerived)
			var started []string
			clearCloseStart = func(argv []string) error {
				started = argv
				return tc.startErr
			}
			t.Cleanup(func() { clearCloseStart = func(argv []string) error { return startDetachedWith(argv) } })
			kill := func(context.Context, []string, io.Writer, io.Writer, ...config.Runtime) int {
				t.Error("the start hook killed the chat itself")
				return 1
			}
			payload := `{"hook_event_name":"SessionStart","source":"clear","session_id":"` + clearCloseSuccessor +
				`","session_title":"Desk","transcript_path":"` + path + `"}`
			var stderr bytes.Buffer
			code := ClearNameWith(nil, strings.NewReader(payload), &bytes.Buffer{}, &stderr, runtime, kill)
			var want []string
			if tc.wantStart {
				want = []string{"internal", "clear-close", clearCloseSuccessor, path}
			}
			if code != 0 || stderr.String() != tc.wantStderr || !slices.Equal(started, want) {
				t.Fatalf("code=%d stderr=%q started=%q; want 0 %q %q (transcript %s)",
					code, stderr.String(), started, tc.wantStderr, want, path)
			}
			name, found, err := clearNameStore.Shared().ClearName(context.Background(), clearCloseSuccessor)
			if err != nil || !found || name.Inherited != "Desk" {
				t.Fatalf("successor name=%+v found=%v err=%v, want inherited %q", name, found, err, "Desk")
			}
		})
	}
}

// TestClearCloseEndsTheChatItsPredecessorAsked: the finisher kills the
// successor with --exit when the session its transcript names last typed
// `/clear d` or `/clear e`; a plain /clear kills nothing, and a refused kill,
// a transcript that never names a predecessor and bad arguments fail visibly.
func TestClearCloseEndsTheChatItsPredecessorAsked(t *testing.T) {
	for _, tc := range []struct {
		name       string
		typed      string
		transcript string
		refuse     bool
		args       func(path string) []string
		wantCode   int
		wantKill   []string
		wantStderr string
	}{
		{
			name: "clear e ends the chat", typed: "/clear e", transcript: clearCloseDerived,
			wantKill: []string{"--exit", clearCloseSuccessor},
		},
		{name: "plain clear keeps the chat", typed: "/clear", transcript: clearCloseDerived},
		{
			name: "a refused kill only clears", typed: "/clear d", transcript: clearCloseDerived, refuse: true,
			wantCode: 1, wantKill: []string{"--exit", clearCloseSuccessor},
			wantStderr: "pfm internal clear-close: successor " + clearCloseSuccessor +
				": /clear e did not end the chat, only cleared it: kill refused: no live pane\n",
		},
		{
			name: "a transcript naming no predecessor gives up", typed: "/clear e", transcript: `{"type":"mode"}` + "\n",
			wantCode: 1,
			wantStderr: "pfm internal clear-close: successor " + clearCloseSuccessor +
				": /clear e did not end the chat, only cleared it: successor transcript {path}, after waiting 10s: " +
				"it names no cleared session\n",
		},
		{
			name: "a relative transcript is refused", typed: "/clear e", transcript: clearCloseDerived,
			args:       func(string) []string { return []string{clearCloseSuccessor, "claude/x.jsonl"} },
			wantCode:   2,
			wantStderr: "usage: pfm internal clear-close {successor session id} {absolute transcript path}\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := clearCloseFixture(t, t.TempDir(), tc.typed, time.UnixMilli(1796324028550), tc.transcript)
			args := []string{clearCloseSuccessor, path}
			if tc.args != nil {
				args = tc.args(path)
			}
			var killed []string
			kill := func(_ context.Context, args []string, _, stderr io.Writer, _ ...config.Runtime) int {
				killed = args
				if tc.refuse {
					_, _ = io.WriteString(stderr, "no live pane\n")
					return 1
				}
				return 0
			}
			fake := clock.NewFake(time.UnixMilli(1796324028550))
			var stderr bytes.Buffer
			var code int
			testwait.Drive(t, "clear-close finishes", fake, func() {
				code = clearCloseWith(args, &stderr, config.Runtime{}, kill, fake)
			})
			wantStderr := strings.ReplaceAll(tc.wantStderr, "{path}", path)
			if code != tc.wantCode || stderr.String() != wantStderr || !slices.Equal(killed, tc.wantKill) {
				t.Fatalf("code=%d stderr=%q kill=%q; want %d %q %q (transcript %s)",
					code, stderr.String(), killed, tc.wantCode, wantStderr, tc.wantKill, path)
			}
		})
	}
}
