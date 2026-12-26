//go:build jail

package chatrouter

import (
	"os"
	"os/exec"
	"testing"
)

// A watch hook gets the chat's socket from the terminal crosschat hands it: a tmux socket by its name, a
// Herdr socket by its path, none as empty, never the caller's own leftover.
func TestAWatchHookReadsTheChatsSocket(t *testing.T) {
	for _, test := range []struct{ terminal, want string }{
		{"tmux:/tmp/tmux-1/cc-1700-2:%4", "cc-1700-2"},
		{"herdr:/run/herdr/h.sock:term_1", "/run/herdr/h.sock"},
		{"", ""},
	} {
		command := exec.Command("sh", "-c", hookFacts+`printf '%s|%s' "$CC_CHAT_SOCKET" "$CC_CHAT_NAME"`)
		command.Env = append(
			os.Environ(),
			"CC_CHAT_SOCKET=stale",
			"CROSSCHAT_CHAT_NAME=w1",
			"CROSSCHAT_CHAT_TERMINAL="+test.terminal,
		)
		out, err := command.Output()
		if want := test.want + "|w1"; err != nil || string(out) != want {
			t.Errorf("hook of a chat in %q read %q, %v; want %q", test.terminal, out, err, want)
		}
	}
}
