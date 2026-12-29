package chatrouter

import (
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// An opened chat hands the terminal its own command when it runs in this pane, else its window's attach line.
func TestOpenedLine(t *testing.T) {
	tmux := chat.CallTarget{Backend: spawn.BackendTmux, SocketPath: "/fleet/cc-1", Pane: "%0"}
	attach := []string{"tmux", "-S", "/other/cc-1", "attach"}
	for _, row := range []struct {
		name   string
		opened Opened
		want   string
	}{
		{
			name:   "in this pane",
			opened: Opened{Run: []string{"claude", "a b"}, Dir: "/work", Env: []string{"A=1"}},
			want:   `'exec' 'env' '-C' '/work' 'A=1' 'claude' 'a b'`,
		},
		{name: "already in front", opened: Opened{Seat: tmux}, want: ""},
		{
			name:   "a window of another tmux server",
			opened: Opened{Attach: attach, Seat: chat.CallTarget{Backend: spawn.BackendTmux, SocketPath: "/other/cc-1"}},
			want:   `TMUX= 'tmux' '-S' '/other/cc-1' 'attach'`,
		},
		{
			name:   "a Herdr pane",
			opened: Opened{Attach: []string{"herdr", "attach"}, Seat: chat.CallTarget{Backend: spawn.BackendHerdr}},
			want:   `'herdr' 'attach'`,
		},
	} {
		if got := row.opened.Line(paths.Values{TmuxDir: "/fleet"}); got != row.want {
			t.Errorf("%s: Line = %q, want %q", row.name, got, row.want)
		}
	}
}
