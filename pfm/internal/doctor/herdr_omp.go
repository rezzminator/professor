package doctor

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/installer"
)

// printHerdrOMPHomes prints one herdr-integration row per omp home of machines, on a host whose herdr is binary
// ("" for none): ok for a current omp integration, a FAIL for a missing one, since every omp pane then reads idle
// and none comes back after a Herdr restart, and a WARN for an outdated one or a state that could not be read.
func printHerdrOMPHomes(
	ctx context.Context, stdout io.Writer, dependencies Dependencies, binary string, machines []config.Config,
) (warnings, failures int) {
	if binary == "" {
		return 0, 0
	}
	omp := herdr.Label(pfmengine.OMP)
	var seen []string
	for i := range machines {
		for _, account := range machines[i].OMPAccounts {
			home := account.Home
			if slices.Contains(seen, home) {
				continue
			}
			seen = append(seen, home)
			state, err := installer.HerdrOMPState(ctx, dependencies.Runner, binary, home)
			fix := herdr.OMPIntegrationCommand(herdr.HostBinary(dependencies.Env.Get), home)
			switch {
			case err != nil:
				warnings += printRow(stdout, "%s WARN need=herdr %s integration checked=%s error=%q — fix: %s\n",
					herdrIntegrationRow, omp, home, err.Error(), herdrFixStatus)
			case strings.HasPrefix(state, herdr.IntegrationCurrent):
				fmt.Fprintf(stdout, "%s ok %s: herdr integration %s\n", herdrIntegrationRow, omp, state)
			case strings.HasPrefix(state, herdr.IntegrationMissing):
				failures += printRow(stdout, "%s FAIL need=herdr %s integration checked=%s state=%q — fix: %s\n",
					herdrIntegrationRow, omp, home, state, fix)
			default:
				warnings += printRow(
					stdout,
					"%s WARN need=current herdr %s integration checked=%s state=%q — fix: %s\n",
					herdrIntegrationRow,
					omp,
					home,
					state,
					fix,
				)
			}
		}
	}
	return warnings, failures
}
