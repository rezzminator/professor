package doctor

import (
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// checkRetiredLists judges the load of the clone's retired lists every doctor
// check that needs one shares; a list that cannot load is one FAIL row, and
// those checks then run on empty lists.
func checkRetiredLists(stdout io.Writer, lists retired.Lists, err error) (retired.Lists, int) {
	if err != nil {
		fmt.Fprintf(stdout, "doctor: retired_lists FAIL %v — restore %s in the clone\n", err, retired.FileRel)
		return retired.Lists{}, 1
	}
	return lists, 0
}

// printRetiredClaudePluginsDoctor warns once per plugin the retired lists
// retire (lists.ClaudePluginsRetired) that still leaves a trace in the Claude store
// of home or one of dirs (installer.RetiredClaudePluginGaps), naming each and
// pfm install as the repair, or one install keeps (still planned by build, or
// its successor cannot be installed or does not run); a
// record it cannot read is one failure. An unread marketplace list judges by
// claude.plugins alone, and each gap's repair names that list first: install
// removes no retired plugin while it is unread; the claude_plugins check fails it.
// Then it warns once per trace a renamed plugin's user still carries
// (installer.PluginRenameGaps, pfm.config.json at configPath among them), and
// last for each new default plugin (printDefaultClaudePluginsDoctor).
func printRetiredClaudePluginsDoctor(
	stdout io.Writer,
	env paths.Env,
	home, configPath string,
	dirs []string,
	lists retired.Lists,
	build installer.ClaudePluginBuild,
	listsRead bool,
	tally *doctorTally,
) {
	build, marketErr := build.WithMarketplacePlugins()
	gaps, err := installer.RetiredClaudePluginGaps(
		home, dirs, lists.ClaudePluginsRetired(), lists.ClaudePlugins, build,
	)
	if err != nil {
		tally.failures += printRow(stdout, "doctor: claude_plugins could not look for retired plugins: %v\n", err)
	}
	if marketErr != nil {
		for index := range gaps {
			gaps[index].Fix = "pfm install --yes removes no retired plugin while the marketplace plugin list is unread (" +
				marketErr.Error() + "); repair that first, then " + installer.ClaudePluginRepair
		}
	}
	printClaudePluginGaps(stdout, gaps, tally, func(installer.ClaudePluginGap) bool { return false })
	renameGaps, err := installer.PluginRenameGaps(env, home, build.SourceRepo, configPath, dirs, lists.ClaudePlugins,
		installer.StayingRetiredClaudePlugins(home, dirs, lists.ClaudePlugins, build), tally.ignored...)
	if err != nil {
		tally.failures += printRow(
			stdout,
			"doctor: claude_plugins could not look for renamed plugins' traces: %v\n",
			err,
		)
	}
	printClaudePluginGaps(stdout, renameGaps, tally, func(installer.ClaudePluginGap) bool { return false })
	printDefaultClaudePluginsDoctor(stdout, home, configPath, lists, listsRead, tally)
}

// printDefaultClaudePluginsDoctor warns once per default plugin the machine
// file at configPath leaves out of an explicit claude.plugins that this host
// was never offered (installer.DefaultPluginGaps), pfm install --yes adding
// it; a file or record it cannot read is one failure. Unread retired lists
// (listsRead false, already one retired_lists FAIL) skip the check, as a
// renamed entry would read as its successor missing.
func printDefaultClaudePluginsDoctor(
	stdout io.Writer, home, configPath string, lists retired.Lists, listsRead bool, tally *doctorTally,
) {
	if !listsRead {
		fmt.Fprintln(
			stdout,
			"doctor: claude_plugins did not look for new default plugins: the retired lists are unread",
		)
		return
	}
	gaps, err := installer.DefaultPluginGaps(home, configPath, lists)
	if err != nil {
		tally.failures += printRow(stdout, "doctor: claude_plugins could not look for new default plugins: %v\n", err)
		return
	}
	printClaudePluginGaps(stdout, gaps, tally, func(installer.ClaudePluginGap) bool { return false })
}
