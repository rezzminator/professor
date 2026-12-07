package paths

import (
	"os"
	"strconv"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// TestTmuxDirUnder: the socket directory tmux -L derives from TMUX_TMPDIR,
// the system temp directory standing in for an empty one.
// With an engine account the account's pfm resolves the launching user's
// directory; the launching user and a third uid keep their own.
func TestTmuxDirUnder(t *testing.T) {
	self := os.Getuid()
	for _, pair := range []struct {
		name string
		pair *engineaccount.Pair
		uid  int
	}{
		{"no engine account", nil, self},
		{"running as the account", &engineaccount.Pair{Account: engineaccount.Account{UID: self}, LaunchUID: self + 5}, self + 5},
		{"running as the launching user", &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5}, LaunchUID: self}, self},
		{"running as a third uid", &engineaccount.Pair{Account: engineaccount.Account{UID: self + 5}, LaunchUID: self + 6}, self},
	} {
		t.Cleanup(engineaccount.Use(pair.pair))
		uid := strconv.Itoa(pair.uid)
		for tmuxTmpDir, want := range map[string]string{
			"":         "/tmp/tmux-" + uid,
			"/srv/tmx": "/srv/tmx/tmux-" + uid,
		} {
			if got := TmuxDirUnder(tmuxTmpDir); got != want {
				t.Errorf("%s: TmuxDirUnder(%q) = %q, want %q", pair.name, tmuxTmpDir, got, want)
			}
		}
	}
}
