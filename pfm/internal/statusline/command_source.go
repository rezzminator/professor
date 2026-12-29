package statusline

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// commandOutputLimit is how much of a command's output is kept: a row needs one
// line, and a flooding command must not grow the daemon.
const commandOutputLimit = 4096

// commandSource runs one configured source's argv, with no shell, from dir; its
// value is the first line of the output.
func commandSource(runner deps.Runner, dir string, spec pfmconfig.StatuslineSource) source.Source {
	return source.Source{
		Name: spec.Name, TTL: spec.TTL, Timeout: spec.Timeout, Command: true,
		Fetch: func(ctx context.Context, _ string) (any, error) {
			result, err := runner.Run(ctx, spec.Argv, deps.RunOptions{
				Dir: dir, ProcessGroup: true, WaitDelay: 250 * time.Millisecond, OutputLimit: commandOutputLimit,
			})
			if err != nil {
				return nil, err
			}
			if result.ExitCode != 0 {
				return nil, fmt.Errorf("exit status %d: %s", result.ExitCode, deps.FirstLine(string(result.Stderr)))
			}
			line, _, _ := strings.Cut(string(result.Stdout), "\n")
			return strings.ToValidUTF8(strings.TrimSpace(line), ""), nil
		},
	}
}

var sgrSequence = lazyregexp.MustCompile("\x1b\\[[0-9;:]*m")

// printable keeps a line's text and colours and drops every other escape
// sequence and control character, so a command never moves the cursor.
func printable(line string) string {
	clean := func(text string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r == '\t':
				return ' '
			case unicode.IsControl(r):
				return -1
			}
			return r
		}, ansi.Strip(text))
	}
	var out strings.Builder
	last := 0
	for _, at := range sgrSequence.FindAllStringIndex(line, -1) {
		out.WriteString(clean(line[last:at[0]]))
		out.WriteString(line[at[0]:at[1]])
		last = at[1]
	}
	out.WriteString(clean(line[last:]))
	return out.String()
}

// commandRow is one configured source's status-line row: the command's line,
// marked stale while it fails, or why there is none; "" for an empty line.
func commandRow(runtime Runtime, name string) string {
	if runtime.Source == nil {
		return ""
	}
	answer, err := runtime.Source(name, name)
	if err != nil { // told once by the reader
		return cWarn + name + " source daemon down" + reset
	}
	var line string
	good, err := answer.Decode(&line)
	switch {
	case err != nil:
		fmt.Fprintf(runtime.Warn, "statusline: source %s: decode its value: %v\n", name, err)
		return cWarn + name + "!" + reset
	case good:
		row := printable(line)
		suffix := ""
		if answer.Error != "" {
			suffix = " " + cWarn + "stale" + reset
			if row == "" {
				row = name
			}
		}
		if runtime.Columns > 4 {
			row = ansi.Truncate(row, max(0, runtime.Columns-4-ansi.StringWidth(suffix)), "…")
		}
		if row == "" {
			return ""
		}
		return row + reset + suffix
	case answer.Error != "": // told once by the daemon
		return cWarn + name + "!" + reset
	default: // the first run is still going
		return dim + name + " …" + reset
	}
}
