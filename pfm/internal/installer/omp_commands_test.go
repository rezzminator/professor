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

// TestOMPCommandTakesOverItsFormerSource: a command generated from a skill is
// still pfm's once its text is omp's own.
func TestOMPCommandTakesOverItsFormerSource(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	path := filepath.Join(home, "commands", "closeout.md")
	writeFixture(t, path, "---\n"+ompCommandMark+"templates/global/skills/closeout/SKILL.md by pfm install\n---\nold\n")
	var output bytes.Buffer
	e := &engine{apply: true, options: Options{Mode: ModeApply, Home: home, SourceRepo: home, Stdout: &output}}
	command := ompCommands[1]
	if err := e.wireOMPCommand(home, command); err != nil {
		t.Fatal(err)
	}
	own, err := readAsset("omp/closeout.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := readFixture(t, path); got != string(command.render(own)) {
		t.Fatalf("/closeout after install:\n%s\noutput:\n%s", got, output.String())
	}
}
