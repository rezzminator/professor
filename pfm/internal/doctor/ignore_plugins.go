package doctor

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	"github.com/rezzminator/professor/pfm/internal/installer"
)

// ignoredPlugins is doctor.ignorePlugins: the plugins no doctor row judges.
type ignoredPlugins []string

func (ignored ignoredPlugins) has(name string) bool { return slices.Contains(ignored, name) }

// gaps drops every gap about an ignored plugin, in each shape a gap names one.
func (ignored ignoredPlugins) gaps(gaps []installer.ClaudePluginGap) []installer.ClaudePluginGap {
	return slices.DeleteFunc(slices.Clone(gaps), func(gap installer.ClaudePluginGap) bool {
		return slices.ContainsFunc(ignored, func(name string) bool {
			return installer.ClaudePluginGapNames(gap.Problem, name) ||
				strings.HasPrefix(gap.Problem, "default plugin "+name+" ") ||
				strings.HasPrefix(gap.Problem, name+" was renamed ") ||
				strings.Contains(gap.Problem, " was renamed "+name+" ")
		})
	})
}

func (ignored ignoredPlugins) targets(targets []installer.ClaudePluginTarget) []installer.ClaudePluginTarget {
	return slices.DeleteFunc(
		targets,
		func(target installer.ClaudePluginTarget) bool { return ignored.has(target.Name) },
	)
}

// printIgnoredPlugins prints one IGNORED row per ignored plugin, saying so when
// no config dir of dirs records an installed plugin of that name, or when a
// record that cannot be read leaves that unknown.
func printIgnoredPlugins(stdout io.Writer, ignored ignoredPlugins, dirs []string) {
	installed := map[string]bool{}
	var unread error
	for _, dir := range dirs {
		installs, err := claudeplugin.ReadInstalls(dir)
		if err != nil {
			unread = err
			continue
		}
		for id := range installs {
			name, _, _ := strings.Cut(id, "@")
			installed[name] = true
		}
	}
	for _, name := range ignored {
		note := ""
		switch {
		case installed[name]:
		case unread != nil:
			note = " — could not look whether it is installed: " + installer.EscapeControl(unread.Error())
		default:
			note = " — no installed plugin has this name"
		}
		fmt.Fprintf(
			stdout,
			"doctor: plugin %s: IGNORED (doctor.ignorePlugins)%s\n",
			installer.EscapeControl(name),
			note,
		)
	}
}

// doctorTally is the two-tier count `Run` threads through every row: warnings are advisory;
// failures mean `pfm install --yes` missed required state or a required dependency is unavailable.
// Only failures gate `pfm update` (internal/update/run.go), read from the summary lines;
// warnings are reported as a delta against the pre-update baseline.
type doctorTally struct {
	warnings int
	failures int
	// ignored is doctor.ignorePlugins: every plugin row asks it first.
	ignored ignoredPlugins
}

func (t *doctorTally) warn() { t.warnings++ }
func (t *doctorTally) fail() { t.failures++ }

// printRow prints one row and returns the 1 it adds to a tally.
func printRow(stdout io.Writer, format string, args ...any) int {
	fmt.Fprintf(stdout, format, args...)
	return 1
}
