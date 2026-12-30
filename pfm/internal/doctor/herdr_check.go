package doctor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// The herdr-integration check keeps Herdr's own bundled integration for codex or
// opencode off the host: when one is installed, Herdr holds the pane's agent state
// under its own source and pfm's reporter is locked out of it
// (docs/design/hooks/hooks.md § Herdr reporter). Claude is the other way round:
// Herdr's own Claude integration must be present, exactly once per Claude settings
// store (herdr.ClaudeStores). Herdr's own omp integration is its user's to install or not: pfm reports no omp
// state, so nothing is locked out, and no row judges it. Herdr is optional: a host without it passes.
const (
	herdrIntegrationRow = "doctor: herdr-integration:"
	// herdrStatusBound caps the one subprocess the check starts.
	herdrStatusBound = 20 * time.Second
	// herdrNotInstalled opens the state `herdr integration status` prints for
	// an engine whose bundled integration is absent; every other state
	// (current, outdated, …) is an installed integration.
	herdrNotInstalled = "not installed"
	herdrFixStatus    = "run herdr integration status by hand and repair what it reports, then rerun pfm doctor"
)

// herdrJudgedEngines are the engines whose bundled Herdr integration must not
// be installed, in the order the rows print; Herdr names them by the engine's
// long name.
func herdrJudgedEngines() []string {
	return []string{herdr.Label(pfmengine.Codex), herdr.Label(pfmengine.OpenCode)}
}

// printHerdrDoctor prints the herdr-integration rows and returns their warning
// and failure counts. The binary is $HERDR_BIN_PATH (set inside a Herdr pane),
// else `herdr` on doctor's PATH; neither is not a failure. The status command
// printing one `{engine}: {state} ({path})` line per integration is read
// line by line, by the engine word before the first colon; a command that
// fails, or output without a line for a judged engine, is a WARN naming what
// was seen, never read as "not installed"; home locates Herdr's config.
func printHerdrDoctor(
	ctx context.Context,
	stdout io.Writer,
	dependencies Dependencies, home string,
	machines ...config.Config,
) (warnings, failures int) {
	var herdrBinary herdrExecutable
	herdrBinary.path, herdrBinary.found = resolveHerdrBinary(dependencies.Runner, dependencies,
		func(checked, detail, fix string) {
			herdrBinary.unusable = fmt.Sprintf("%s WARN need=herdr binary checked=%s error=%q — fix: %s\n",
				herdrIntegrationRow, checked, detail, fix)
		})
	// Every status child starts at once; each report waits in its own buffer
	// and prints in the order the reports were started.
	start := func(environment, engines []string, scope, commandPrefix string) func() (int, int) {
		var report bytes.Buffer
		var w, f int
		done := make(chan struct{})
		go func() {
			defer close(done)
			w, f = printHerdrIntegrationHome(
				ctx, &report, dependencies.Runner, herdrBinary, environment, engines, scope, commandPrefix,
			)
		}()
		return func() (int, int) {
			<-done
			_, _ = report.WriteTo(stdout)
			return w, f
		}
	}
	global := start(nil, herdrJudgedEngines(), "", "")
	codex := herdr.Label(pfmengine.Codex)
	seen := map[string]bool{}
	var homes []func() (int, int)
	for i := range machines {
		for _, home := range machines[i].CodexHomes() {
			if seen[home] {
				continue
			}
			seen[home] = true
			scope := " engine=" + codex + " home=" + home
			if home == "" {
				homes = append(homes, func() (int, int) {
					return printRow(
						stdout,
						"%s WARN%s: managed integration home is empty\n",
						herdrIntegrationRow,
						scope,
					), 0
				})
				continue
			}
			homes = append(homes, start(
				deps.EnvironmentWith("CODEX_HOME", home),
				[]string{codex},
				scope,
				"CODEX_HOME="+cmdparse.Quote(home)+" ",
			))
		}
	}
	warnings, failures = global()
	var claudeDirs []string
	for i := range machines {
		for _, dir := range machines[i].ClaudeConfigDirs() {
			if !slices.Contains(claudeDirs, dir) {
				claudeDirs = append(claudeDirs, dir)
			}
		}
	}
	w, f := printHerdrClaudeStores(stdout, dependencies, home, claudeDirs)
	warnings += w
	failures += f
	for _, report := range homes {
		w, f := report()
		warnings += w
		failures += f
	}
	return warnings, failures
}

func printHerdrIntegrationHome(
	ctx context.Context,
	stdout io.Writer,
	runner deps.Runner,
	herdrBinary herdrExecutable,
	environment, engines []string,
	scope, commandPrefix string,
) (warnings, failures int) {
	fixStatus := strings.Replace(herdrFixStatus, "run herdr", "run "+commandPrefix+"herdr", 1)
	warn := func(need, checked, key, detail string) {
		warnings += printRow(
			stdout,
			"%s WARN need=%s checked=%s %s=%q — fix: %s\n",
			herdrIntegrationRow,
			need,
			checked,
			key,
			detail,
			fixStatus,
		)
	}
	binary := herdrBinary.path
	if binary == "" {
		if herdrBinary.found {
			fmt.Fprintf(stdout, "%s ok n/a (herdr not installed)%s\n", herdrIntegrationRow, scope)
		} else {
			warnings += printRow(stdout, "%s", herdrBinary.unusable)
		}
		return warnings, failures
	}

	command := "herdr integration status" + scope
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(herdrStatusBound))
	defer cancel()
	result, err := runner.Run(bounded, []string{binary, "integration", "status"}, deps.RunOptions{
		WaitDelay: 2 * time.Second, ProcessGroup: true, Env: environment,
	})
	switch {
	case bounded.Err() != nil:
		warn("integration status", command, "error", fmt.Sprintf("timed out after %s", herdrStatusBound))
		return warnings, failures
	case err != nil:
		warn("integration status", command, "error", err.Error())
		return warnings, failures
	case result.ExitCode != 0:
		warnings += printRow(stdout, "%s WARN need=integration status checked=%s exit=%d stderr=%q — fix: %s\n",
			herdrIntegrationRow, command, result.ExitCode, capturedLine(result.Stderr, "empty"), fixStatus)
		return warnings, failures
	}

	states := herdrIntegrationStates(result.Stdout)
	var unread []string
	for _, engine := range engines {
		state, found := states[engine]
		switch {
		case !found:
			unread = append(unread, engine)
		case !strings.HasPrefix(state, herdrNotInstalled):
			failures += printRow(
				stdout,
				"%s FAIL need=no bundled %s integration checked=%s state=%q — fix: %sherdr integration uninstall %s\n",
				herdrIntegrationRow,
				engine,
				command,
				state,
				commandPrefix,
				engine,
			)
			fmt.Fprintf(
				stdout,
				"doctor: herdr integration %s installed%s — a second reporter on pfm panes; run %sherdr integration uninstall %s\n",
				engine,
				scope,
				commandPrefix,
				engine,
			)
		}
	}
	if len(unread) > 0 {
		warn("integration status", command, "error", "no line for "+strings.Join(unread, ", ")+" in the output")
	}
	if warnings == 0 && failures == 0 {
		fmt.Fprintf(
			stdout,
			"%s ok %s: no bundled Herdr integration installed\n",
			herdrIntegrationRow,
			strings.Join(engines, ", ")+scope,
		)
	}
	return warnings, failures
}

// herdrIntegrationStates maps each engine word of a `{engine}: {state}` status
// line to its state text. Lines without a colon are skipped; an installed
// state wins over a "not installed" line of the same engine, whatever the order.
func herdrIntegrationStates(output []byte) map[string]string {
	states := map[string]string{}
	for _, line := range strings.Split(string(output), "\n") {
		engine, state, found := strings.Cut(line, ":")
		engine, state = strings.TrimSpace(engine), strings.TrimSpace(state)
		if !found || engine == "" || state == "" {
			continue
		}
		if previous, seen := states[engine]; !seen || strings.HasPrefix(previous, herdrNotInstalled) {
			states[engine] = state
		}
	}
	return states
}

// resolveHerdrBinary finds the herdr executable: $HERDR_BIN_PATH when set,
// else `herdr` on PATH. An empty binary with ok true means herdr is absent
// (no PATH entry, no variable); a lookup that failed any other way, or a
// variable naming something not executable, is reported through unusable and
// returns ok false.
func resolveHerdrBinary(
	runner deps.Runner, dependencies Dependencies, unusable func(checked, detail, fix string),
) (binary string, ok bool) {
	if configured := dependencies.Env.Get(herdr.EnvBin); configured != "" {
		path, err := runner.LookPath(configured)
		if err != nil {
			unusable(herdr.EnvBin+"="+configured, err.Error(),
				"unset "+herdr.EnvBin+" or point it at the herdr executable, then rerun pfm doctor")
			return "", false
		}
		return path, true
	}
	path, err := runner.LookPath("herdr")
	switch {
	case err == nil:
		return path, true
	case errors.Is(err, exec.ErrNotFound):
		return "", true
	default:
		unusable("herdr on doctor's PATH", err.Error(), "remove the relative entry from PATH, then rerun pfm doctor")
		return "", false
	}
}
