package installer

import (
	"bytes"
	"path/filepath"
	"testing"
)

// TestOMPCommandsKeepTheUsersOwn: a file of a command's name pfm did not write
// survives install and uninstall.
func TestOMPCommandsKeepTheUsersOwn(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	command := filepath.Join(home, "commands", "closeout.md")
	writeFixture(t, command, "mine\n")
	for _, mode := range []Mode{ModeApply, ModeUninstall} {
		var output bytes.Buffer
		e := &engine{apply: true, options: Options{Mode: mode, Home: home, SourceRepo: home, Stdout: &output}}
		if err := e.wireOMPCommand(home, ompCommand{name: "closeout"}); err != nil {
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
