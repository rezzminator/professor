package paths

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// EnsureTmuxDir creates the private socket directory a fresh machine does not
// have yet. Tmux's explicit -S form creates the socket, but not its parent.
// With an engine account the account's pfm never creates it: tmux refuses a
// tmux-{uid} directory another uid owns, so only the launching user makes it.
func EnsureTmuxDir(directory string) error {
	if launch := engineaccount.LaunchUID(); launch != os.Getuid() {
		if _, err := os.Lstat(directory); err != nil {
			return fmt.Errorf("tmux socket directory %s of the launching user (uid %d): %w", directory, launch, err)
		}
	}
	return EnsurePrivateDir("tmux socket directory", directory)
}

// TmuxDirUnder is the socket directory tmux itself derives from a
// TMUX_TMPDIR value — tmux-{uid} beneath it, uid the launching user's
// (engineaccount.LaunchUID), the system temp directory when
// it is empty — so a socket named for tmux -L resolves to the path tmux -S
// takes.
func TmuxDirUnder(tmuxTmpDir string) string {
	if tmuxTmpDir == "" {
		tmuxTmpDir = SystemTempDir()
	}
	return TmuxDirOf(tmuxTmpDir, engineaccount.LaunchUID())
}

// TmuxDirOf is the socket directory tmux keeps for uid under base:
// tmux-{uid}, the name tmux itself gives it.
func TmuxDirOf(base string, uid int) string {
	return filepath.Join(base, "tmux-"+strconv.Itoa(uid))
}
