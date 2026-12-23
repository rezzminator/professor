package installer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// herdrClaudeInstallBound caps one `herdr integration install claude` run.
const herdrClaudeInstallBound = 30 * time.Second

// wireHerdrClaudeIntegration makes Herdr's own Claude integration present on a
// Herdr host: one SessionStart hook per physical settings.json the Claude
// config dirs share (herdr.ClaudeStores). A store without the hook gets one
// install under its chosen dir; a store with one is left as it is, unless it
// is herdr-shield's guarded form (RetireHerdrShieldHook); a store with more is
// left alone and warned.
// Once every store holds the hook, pfm's own native Claude reports are
// released (Options.ReleaseNativeClaudeReports). Uninstall takes back only
// pfm's wrapping: a guarded hook unwraps even while Herdr still runs
// herdr-shield, whose guard handed its panes to the pfm now leaving; Herdr's
// own hooks, none or many, stay as they are and nothing is released.
func (installer *engine) wireHerdrClaudeIntegration(ctx context.Context) error {
	runner := installer.processRunner()
	env := installer.env()
	if !herdr.HostHasHerdr(env.Get, runner.LookPath) {
		installer.skip("herdr claude integration: herdr absent")
		return nil
	}
	dirs := pfmconfig.Config{Accounts: installer.options.ClaudeAccounts}.ClaudeConfigDirs()
	if len(dirs) == 0 {
		dirs = []string{installer.options.ConfigDir}
	}
	var failed error
	for _, store := range herdr.ClaudeStores(dirs) {
		failed = errors.Join(failed, installer.wireHerdrClaudeStore(ctx, runner, store))
	}
	if failed != nil || !installer.apply || installer.options.ReleaseNativeClaudeReports == nil ||
		installer.options.Mode == ModeUninstall {
		return failed
	}
	if err := installer.options.ReleaseNativeClaudeReports(ctx, installer.options.Home); err != nil {
		return installer.fail(fmt.Errorf("herdr claude integration: release pfm's native Claude reports: %w", err))
	}
	return nil
}

func (installer *engine) wireHerdrClaudeStore(ctx context.Context, runner deps.Runner, store herdr.ClaudeStore) error {
	if store.Err != nil {
		return installer.fail(fmt.Errorf("herdr claude integration: %w", store.Err))
	}
	uninstall := installer.options.Mode == ModeUninstall
	if uninstall && len(store.Hooks) != 1 {
		return nil
	}
	switch len(store.Hooks) {
	case 0:
		err := installer.change(
			"herdr claude integration in "+store.Settings+": "+
				herdr.ClaudeIntegrationCommand(herdr.HostBinary(installer.env().Get), store.Chosen),
			func() error { return installer.runHerdrClaudeInstall(ctx, runner, store.Chosen) },
		)
		if err != nil {
			return installer.fail(err)
		}
		return nil
	case 1:
		retirement := RetireHerdrShieldHook(store, installer.options.Home, installer.env())
		if uninstall {
			retirement.Skip = ""
		}
		switch {
		case retirement.Err != nil:
			return installer.fail(retirement.Err)
		case retirement.Skip != "":
			installer.skip(retirement.Skip)
		case retirement.Guarded:
			err := installer.change(
				"herdr claude integration in "+store.Settings+": unwrap "+store.Hooks[0]+" to Herdr's plain hook",
				func() error { return unwrapHerdrShieldHook(store.Settings) },
			)
			if err != nil {
				return installer.fail(err)
			}
		default:
			installer.ok("herdr claude integration in " + store.Settings + ": " + store.Hooks[0])
		}
		return nil
	}
	quoted := make([]string, len(store.Hooks))
	for at, hook := range store.Hooks {
		quoted[at] = fmt.Sprintf("%q", hook)
	}
	message := fmt.Sprintf(
		"herdr claude integration: %s holds %d Herdr hooks, each run on every Claude session start: %s — "+
			"delete all but one, then rerun pfm install",
		store.Settings, len(store.Hooks), strings.Join(quoted, ", "),
	)
	installer.warn(message, nil)
	return nil
}

// runHerdrClaudeInstall runs Herdr's Claude integration install under dir.
func (installer *engine) runHerdrClaudeInstall(ctx context.Context, runner deps.Runner, dir string) error {
	name := herdr.HostBinary(installer.env().Get)
	command := herdr.ClaudeIntegrationCommand(name, dir)
	binary, err := runner.LookPath(name)
	if err != nil {
		return fmt.Errorf("herdr claude integration: %s: resolve %s: %w", command, name, err)
	}
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(herdrClaudeInstallBound))
	defer cancel()
	argv := herdr.ClaudeIntegrationArgv(binary)
	result, err := runner.Run(bounded, argv, deps.RunOptions{
		Env: deps.EnvironmentWith(herdr.ClaudeConfigDirEnv, dir), WaitDelay: 2 * time.Second, ProcessGroup: true,
	})
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("exit %d", result.ExitCode)
	}
	if err != nil {
		return fmt.Errorf("herdr claude integration: %s (argv %q): %w; stderr: %q",
			command, argv, err, strings.TrimSpace(string(result.Stderr)))
	}
	return nil
}

// wireHerdrReloadRule keeps Herdr's local Claude override carrying pfm's
// plugin-reload rule (herdr.SyncReloadRule), so a /reload-plugins spinner never
// reads as a working pane. A host without Herdr, one whose Herdr has not
// fetched its Claude manifest, and an override that is the user's own are left
// as they are; uninstall removes only pfm's. The rule is optional, so every
// fault is a warn row and never fails the install or uninstall.
func (installer *engine) wireHerdrReloadRule(ctx context.Context) {
	env := installer.env()
	home := installer.options.Home
	if installer.options.Mode == ModeUninstall {
		// Ours goes even when Herdr or its remote manifest is gone since install.
		owned, path, err := herdr.OwnsReloadOverride(home, env)
		if err != nil {
			installer.warn("herdr plugin-reload rule: "+err.Error(), err)
			return
		}
		if !owned {
			return
		}
		// A reload Herdr refuses after the file changed is a warn: the change stands and Herdr picks it up at its next start.
		var late error
		err = installer.change("herdr: plugin-reload rule removed from "+path, func() error {
			removed, err := herdr.RemoveReloadRule(ctx, home, env)
			if err != nil && removed {
				late = err
				return nil
			}
			return err
		})
		if err != nil {
			// The rule is optional: a removal it could not make leaves the uninstall going.
			installer.warn("herdr plugin-reload rule: "+err.Error(), err)
			return
		}
		if late != nil {
			installer.warn(late.Error(), late)
		}
		return
	}
	if !herdr.HostHasHerdr(env.Get, installer.processRunner().LookPath) {
		installer.skip("herdr plugin-reload rule: herdr absent")
		return
	}
	state, path, err := herdr.InspectReloadRule(home, env)
	if state == herdr.ReloadUnsplicable {
		installer.warn(
			"herdr's Claude manifest cannot take pfm's plugin-reload rule; left "+path+" as it is: "+err.Error(),
			err,
		)
		return
	}
	if err != nil {
		// The rule is optional: an unreadable manifest or override leaves the install going.
		installer.warn("herdr plugin-reload rule: "+err.Error(), err)
		return
	}
	switch state {
	case herdr.ReloadNoRemote:
		installer.skip("herdr has not fetched its Claude manifest yet; the next chat start adds the plugin-reload rule")
	case herdr.ReloadForeign:
		installer.skip(
			"left your own " + path + " as it is: pfm's plugin-reload rule is not in it; pfm doctor names the cost",
		)
	case herdr.ReloadCurrent:
		installer.ok("herdr: plugin-reload rule present in " + path)
	default:
		// A reload Herdr refuses after the file changed is a warn: the change stands and Herdr picks it up at its next start.
		var late error
		err := installer.change("herdr: plugin-reload rule written into "+path, func() error {
			_, written, err := herdr.SyncReloadRule(ctx, home, env)
			if err != nil && written {
				late = err
				return nil
			}
			return err
		})
		if err != nil {
			// The rule is optional: a write it could not make leaves the install going.
			installer.warn("herdr plugin-reload rule: "+err.Error(), err)
			return
		}
		if late != nil {
			installer.warn(late.Error(), late)
		}
	}
}
