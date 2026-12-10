package hookentry

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
)

// TestClearNameWithEndsTheChatTheClearAsked: the successor of a `/clear d` or
// `/clear e`, read from its predecessor's last typed prompt, runs the e word's
// kill; a plain /clear and a transcript naming no predecessor never kill, a
// refused kill is one stderr line, and the successor is named either way.
func TestClearNameWithEndsTheChatTheClearAsked(t *testing.T) {
	const successor, cleared = "22222222-2222-4222-8222-222222222222", "b4431d75-7834-4afa-b42b-218031bbf11a"
	derived := `{"type":"derived-from","v":1,"sessionId":"` + successor +
		`","sessions":[{"type":"claude_code_session","id":"` + cleared + `","via":"clear"}]}` + "\n"
	for _, tc := range []struct {
		name       string
		typed      string
		transcript string
		refuse     bool
		wantKill   []string
		wantStderr string
	}{
		{name: "clear e ends the chat", typed: "/clear e", transcript: derived, wantKill: []string{"--self", "--exit"}},
		{name: "plain clear keeps the chat", typed: "/clear", transcript: derived},
		{
			name: "a refused kill only clears", typed: "/clear d", transcript: derived, refuse: true,
			wantKill: []string{"--self", "--exit"},
			wantStderr: "pfm internal clear-name: /clear e did not end the chat, only cleared it (fail-open): " +
				"kill refused\n",
		},
		{name: "no predecessor asks nothing", typed: "/clear e", transcript: `{"type":"mode"}` + "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, root := memoryClearName(t)
			configDir := filepath.Join(root, "config")
			if err := os.MkdirAll(configDir, 0o700); err != nil {
				t.Fatal(err)
			}
			history := `{"display":"` + tc.typed + `","pastedContents":{},"timestamp":1796324028550,` +
				`"project":"/work/project","sessionId":"` + cleared + `"}` + "\n"
			if err := os.WriteFile(filepath.Join(configDir, "history.jsonl"), []byte(history), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CLAUDE_CONFIG_DIR", configDir)
			path := filepath.Join(root, "claude", successor+".jsonl")
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			var killed []string
			kill := func(_ context.Context, args []string, _, stderr io.Writer, _ ...config.Runtime) int {
				killed = args
				if tc.refuse {
					_, _ = io.WriteString(stderr, "kill refused\n")
					return 1
				}
				return 0
			}
			payload := `{"hook_event_name":"SessionStart","source":"clear","session_id":"` + successor +
				`","session_title":"Desk","transcript_path":"` + path + `"}`
			var stderr bytes.Buffer
			code := ClearNameWith(nil, strings.NewReader(payload), &bytes.Buffer{}, &stderr, runtime, kill)
			if code != 0 || stderr.String() != tc.wantStderr || !slices.Equal(killed, tc.wantKill) {
				t.Fatalf("code=%d stderr=%q kill=%q; want 0 %q %q (history %s, transcript %s)",
					code, stderr.String(), killed, tc.wantStderr, tc.wantKill, configDir, path)
			}
			name, found, err := clearNameStore.Shared().ClearName(context.Background(), successor)
			if err != nil || !found || name.Inherited != "Desk" {
				t.Fatalf("successor name=%+v found=%v err=%v, want inherited %q", name, found, err, "Desk")
			}
		})
	}
}
