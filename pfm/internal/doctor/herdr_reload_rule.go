package doctor

import (
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// printHerdrReloadRuleDoctor prints the one row for Herdr's Claude override
// (herdr.InspectReloadRule) on a host with Herdr, and returns its warning
// count: a plugin reload rings Herdr unless the override carries pfm's rule.
func printHerdrReloadRuleDoctor(
	stdout io.Writer, dependencies Dependencies, home string, filter warningFilter,
) int {
	if !herdr.HostHasHerdr(dependencies.Env.Get, dependencies.Runner.LookPath) {
		return 0
	}
	state, path, err := herdr.InspectReloadRule(home, dependencies.Env)
	const rings = "herdr: plugin reloads ring Herdr: "
	switch {
	case state == herdr.ReloadUnsplicable:
		return filter.warn(stdout, warnHerdrReloadRule,
			rings+"Herdr's Claude manifest cannot take pfm's rule, so "+path+" cannot be written: "+err.Error(), "")
	case err != nil:
		return filter.warn(stdout, warnHerdrReloadRule, "herdr: cannot check the plugin-reload rule: "+err.Error(), "")
	case state == herdr.ReloadCurrent:
		fmt.Fprintf(stdout, "herdr: plugin reloads stay silent (%s)\n", path)
	case state == herdr.ReloadNoRemote:
		fmt.Fprintln(stdout, "herdr: the plugin-reload rule waits for Herdr's Claude manifest")
	case state == herdr.ReloadMissing:
		return filter.warn(stdout, warnHerdrReloadRule, rings+path+" is missing; run pfm install", "")
	case state == herdr.ReloadStale:
		return filter.warn(stdout, warnHerdrReloadRule,
			rings+path+" is older than Herdr's Claude manifest; run pfm install", "")
	default:
		return filter.warn(stdout, warnHerdrReloadRuleForeign,
			"herdr: "+path+" is your own override without pfm's plugin-reload rule, so plugin reloads ring Herdr", "")
	}
	return 0
}
