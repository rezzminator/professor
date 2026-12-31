package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ensureCrosschatBinary leaves the crosschat of the installed plugin's version behind the stable link
// every chat verb runs, through the plugin's own launcher, which keeps a binary its slot already holds.
// It runs before the steps that name the binary and before the doctor `pfm update` runs.
func (installer *engine) ensureCrosschatBinary(ctx context.Context) error {
	if installer.options.Crosschat == nil {
		return nil
	}
	if override := installer.env().Get(chatrouter.EnvBin); override != "" {
		installer.ok(chatrouter.EnvBin + " names the crosschat to run: " + override)
		return nil
	}
	link := paths.CrosschatBinary(installer.env(), installer.options.Home)
	if info, err := os.Lstat(link); err == nil && info.Mode()&fs.ModeSymlink == 0 {
		if paths.ExecutableFile(link) == nil {
			installer.skip("crosschat binary: " + link + " is not a link pfm's install makes; left as is")
			return nil
		}
	}
	source, err := installer.crosschatPluginSource(ctx)
	if err != nil {
		if paths.ExecutableFile(link) == nil && errors.Is(err, fs.ErrNotExist) {
			installer.ok("crosschat binary at " + link + " (no plugin here to take a version from)")
			return nil
		}
		if !installer.apply && errors.Is(err, fs.ErrNotExist) {
			return installer.change("put crosschat's binary at "+link+" through the crosschat plugin's launcher", nil)
		}
		return installer.fail(fmt.Errorf("crosschat: no binary put at %s: %w", link, err))
	}
	version, err := goPluginCheckoutVersion(source)
	if err != nil {
		return installer.fail(fmt.Errorf("crosschat: no binary put at %s: %w", link, err))
	}
	slot := version + "/" + chatEnginePlugin
	if target, err := os.Readlink(link); err == nil && target == slot && paths.ExecutableFile(link) == nil {
		installer.ok("crosschat " + version + " binary at " + link)
		return nil
	}
	err = installer.change("put crosschat "+version+"'s binary at "+link, func() error {
		launcher := filepath.Join(source, "libexec", chatEnginePlugin)
		command := pluginServiceCommand{installer: installer, ctx: ctx, name: chatEnginePlugin}
		if _, err := command.run([]string{launcher, pluginLauncherArg},
			paths.EnvCrosschatHome+"="+filepath.Dir(filepath.Dir(link)), pluginServiceLaunchTimeout); err != nil {
			return err
		}
		// The launcher reads the version itself: a plugin that moved on meanwhile names its own slot.
		now, err := goPluginCheckoutVersion(source)
		if err != nil {
			return err
		}
		want := now + "/" + chatEnginePlugin
		if target, err := os.Readlink(link); err != nil || target != want {
			return fmt.Errorf("%s left the link at %q, not %s (%v)", launcher, target, want, err)
		}
		return paths.ExecutableFile(link)
	})
	if err != nil {
		return installer.fail(fmt.Errorf("crosschat %s: no binary at %s: %s — fix: run pfm install --yes once "+
			"github.com is reachable, or make -C pfm host-install in the Professor clone (needs Go)",
			version, link, strings.ReplaceAll(err.Error(), "\n", " ")))
	}
	return nil
}

// crosschatPluginSource is the folder of the crosschat plugin whose launcher serves this host: the copy
// Claude Code installed (a checkout host's checkout), else the source clone's own, initialised if it is a
// submodule nobody checked out. An error wrapping fs.ErrNotExist means there is none.
func (installer *engine) crosschatPluginSource(ctx context.Context) (string, error) {
	build, err := installer.claudePluginBuild()
	if err != nil {
		build.Unlisted = nil // the plugin step reports the unread marketplace
	}
	dir := installer.options.PrimaryConfigDir
	if dir == "" {
		dir = installer.options.ConfigDir
	}
	targets := ClaudePluginTargets(build)
	for index := range targets {
		target := &targets[index]
		if !target.Own || target.Name != chatEnginePlugin || target.InstallOnly {
			continue
		}
		source := target.Checkout
		if !target.Local {
			installs, err := readClaudeInstalls(dir)
			if err != nil {
				return "", fmt.Errorf("cannot read the plugin's install record: %w", err)
			}
			source = ""
			if len(installs[target.ID]) > 0 {
				source = userInstallPath(installs[target.ID])
			}
		}
		if source != "" && hasCrosschatLauncher(source) {
			return source, nil
		}
	}
	if build.SourceRepoErr != nil {
		return "", fmt.Errorf("cannot resolve the Professor clone: %w", build.SourceRepoErr)
	}
	source := filepath.Join(build.SourceRepo, "plugins", chatEnginePlugin, "plugins", chatEnginePlugin)
	if !hasCrosschatLauncher(source) && uninitialisedSubmodule(build.SourceRepo, chatEnginePlugin) {
		if err := installer.initialiseSubmodule(ctx, build.SourceRepo, chatEnginePlugin); err != nil {
			return "", fmt.Errorf("%w — fix: git -C %s submodule update --init -- plugins/%s, then pfm install --yes",
				err, build.SourceRepo, chatEnginePlugin)
		}
	}
	if _, err := os.Stat(build.SourceRepo); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("no installed plugin and no Professor clone at %s: %w — fix: install Claude Code, "+
			"then pfm install --yes", build.SourceRepo, fs.ErrNotExist)
	}
	if !hasCrosschatLauncher(source) {
		return "", fmt.Errorf("no launcher at %s: %w — fix: git -C %s submodule update --init -- plugins/%s, "+
			"then pfm install --yes", filepath.Join(source, "libexec", chatEnginePlugin), fs.ErrNotExist,
			build.SourceRepo, chatEnginePlugin)
	}
	return source, nil
}

func hasCrosschatLauncher(source string) bool {
	_, err := os.Stat(filepath.Join(source, "libexec", chatEnginePlugin))
	return err == nil
}
