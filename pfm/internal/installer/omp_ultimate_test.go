package installer

import (
	"bytes"
	"path/filepath"
	"testing"
)

// TestOMPUltimateKeepsTheUsersOwnCommand: a file of that name pfm did not write
// survives install and uninstall.
func TestOMPUltimateKeepsTheUsersOwnCommand(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	command := filepath.Join(home, "commands", "ultimate.md")
	writeFixture(t, command, "mine\n")
	for _, mode := range []Mode{ModeApply, ModeUninstall} {
		var output bytes.Buffer
		e := &engine{apply: true, options: Options{Mode: mode, Home: home, SourceRepo: home, Stdout: &output}}
		if err := e.wireOMPUltimate(home); err != nil {
			t.Fatal(err)
		}
		if got := readFixture(t, command); got != "mine\n" {
			t.Fatalf("mode %v rewrote the user's command: %q", mode, got)
		}
		if want := "  warn    keep " + command + " as it is: pfm did not write it\n"; output.String() != want {
			t.Fatalf("mode %v: output %q, want %q", mode, output.String(), want)
		}
	}
}
