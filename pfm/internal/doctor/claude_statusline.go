package doctor

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// printClaudeStatusLineDoctor reports claude.statusLine and returns the warnings it counts. Unset, it
// prints nothing: the launch runs pfm's own status line, as it does for a value naming pfm's. Set, the
// command's first word must resolve to an executable, else one warning names the key, the value and
// the fix.
func printClaudeStatusLineDoctor(stdout io.Writer, runtime config.Runtime, runner deps.Runner) int {
	command := runtime.Config.Claude.StatusLine
	if command == "" || claudelaunch.OwnStatusLine(command, runtime.Paths.Home) {
		return 0
	}
	own := claudelaunch.StatusLineCommand(runtime.Paths.Home)
	source := runtime.Config.Source(config.KeyClaudeStatusLine)
	program := statusLineProgram(command, runtime.Paths.Home)
	resolved, err := runner.LookPath(program)
	if err != nil {
		where := runtime.Config.Path
		if where == "" {
			where = "the machine config"
		}
		return printRow(stdout,
			"doctor: config %s=%s (%s) UNRESOLVED: %s is not an executable (%v) — fix: point %s in %s at an "+
				"executable command, or remove it to run %s\n",
			config.KeyClaudeStatusLine, command, source, program, err, config.KeyClaudeStatusLine, where, own)
	}
	fmt.Fprintf(stdout, "doctor: config %s=%s (%s) ok — the Claude status line runs this command (%s), not %s\n",
		config.KeyClaudeStatusLine, command, source, resolved, own)
	return 0
}

// statusLineProgram is the command's first word as the shell Claude Code runs it in reads it: a
// leading ~/, $HOME/ or ${HOME}/ is the home folder.
// shortcut: the first word is split at whitespace, so a quoted path holding a space reads as two
// words; upgrade to a shell-words parser when such a path is needed.
func statusLineProgram(command, home string) string {
	word := strings.Fields(command)[0]
	for _, prefix := range []string{"~/", "$HOME/", "${HOME}/"} {
		if rest, ok := strings.CutPrefix(word, prefix); ok {
			return filepath.Join(home, rest)
		}
	}
	return word
}
