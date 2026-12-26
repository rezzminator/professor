package config

import (
	"path/filepath"
	"testing"
)

// Roster order, each account's own ConfigDir, an account without one skipped, a
// directory named twice kept once; no accounts yield no guessed default home.
func TestClaudeConfigDirsFollowsTheRosterOnce(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	first := DefaultAccountDir(home, 1)
	second := filepath.Join(home, ".cc", "2")
	third := filepath.Join(home, ".cc", "3")
	machine := Config{Accounts: []Account{
		{ID: 2, ConfigDir: second},
		{ID: 1, ConfigDir: first},
		{ID: 4},
		{ID: 5, ConfigDir: second},
		{ID: 6, ConfigDir: first},
		{ID: 3, ConfigDir: third},
	}}
	wantEqual(t, "ClaudeConfigDirs()", machine.ClaudeConfigDirs(), []string{second, first, third})
	if got := (Config{}).ClaudeConfigDirs(); len(got) != 0 {
		t.Fatalf("empty roster ClaudeConfigDirs() = %v, want none", got)
	}
}
