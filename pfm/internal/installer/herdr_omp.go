package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// herdrOMPBound caps one `herdr integration` run.
const herdrOMPBound = 30 * time.Second

// wireHerdrOMPIntegration makes Herdr's own omp integration, the one reporter of an omp pane's state and session,
// present and current in every omp home on a Herdr host. A current one is left as it is. Uninstall never calls it:
// the integration is Herdr's. An omp already open loads it at its next start.
func (installer *engine) wireHerdrOMPIntegration(ctx context.Context) error {
	const row = "herdr omp integration"
	runner, env := installer.processRunner(), installer.env()
	if !herdr.HostHasHerdr(env.Get, runner.LookPath) {
		installer.skip(row + ": herdr absent")
		return nil
	}
	if len(installer.options.OMPHomes) == 0 {
		installer.skip(row + ": no omp home in use")
		return nil
	}
	name := herdr.HostBinary(env.Get)
	binary, err := runner.LookPath(name)
	if err != nil {
		return installer.fail(fmt.Errorf("%s: resolve %s: %w", row, name, err))
	}
	var failed error
	for _, home := range installer.ompHomesPresent() {
		state, err := HerdrOMPState(ctx, runner, binary, home)
		if err != nil {
			failed = errors.Join(failed, installer.fail(fmt.Errorf("%s in %s: %w", row, home, err)))
			continue
		}
		switch {
		case strings.HasPrefix(state, herdr.IntegrationCurrent):
			installer.ok(row + ": " + state)
		case strings.HasPrefix(state, herdr.IntegrationMissing), strings.HasPrefix(state, herdr.IntegrationOutdated):
			command := herdr.OMPIntegrationCommand(name, home)
			if err := installer.change(row+" in "+home+": "+command, func() error {
				_, err := runHerdrOMP(ctx, runner, herdr.OMPIntegrationArgv(binary), home)
				return err
			}); err != nil {
				failed = errors.Join(failed, installer.fail(fmt.Errorf("%s: %s: %w", row, command, err)))
			}
		default:
			installer.warn(fmt.Sprintf("%s in %s: left as it is, herdr says %q", row, home, state), nil)
		}
	}
	return failed
}

// HerdrOMPState is what `herdr integration status` says of Herdr's omp integration in home, an omp agent
// directory: a state opening with herdr.IntegrationMissing, IntegrationOutdated or IntegrationCurrent. An answer
// about another directory is an error.
func HerdrOMPState(ctx context.Context, runner deps.Runner, binary, home string) (string, error) {
	output, err := runHerdrOMP(ctx, runner, []string{binary, "integration", "status"}, home)
	if err != nil {
		return "", err
	}
	engine := herdr.Label(pfmengine.OMP)
	state, found := herdr.IntegrationStates(output)[engine]
	if !found {
		return "", fmt.Errorf("herdr integration status printed no line for %s", engine)
	}
	if extensions := filepath.Join(
		home,
		"extensions",
	); !strings.Contains(
		state,
		"("+extensions+string(filepath.Separator),
	) {
		return "", fmt.Errorf("herdr integration status answers for another directory than %s: %q", extensions, state)
	}
	return state, nil
}

func runHerdrOMP(ctx context.Context, runner deps.Runner, argv []string, home string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(herdrOMPBound))
	defer cancel()
	result, err := runner.Run(bounded, argv, deps.RunOptions{
		Env: herdr.OMPIntegrationEnv(os.Environ(), home), WaitDelay: 2 * time.Second, ProcessGroup: true,
	})
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("exit %d", result.ExitCode)
	}
	if err != nil {
		return nil, fmt.Errorf("run %q: %w; stderr: %q", argv, err, strings.TrimSpace(string(result.Stderr)))
	}
	return result.Stdout, nil
}
