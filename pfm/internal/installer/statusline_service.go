package installer

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// The status-line source daemon's service: the systemd unit on Linux, the
// launch agent on macOS.
const (
	statuslineUnitName     = source.SystemdUnit
	statuslineLaunchdLabel = source.LaunchdLabel
	statuslineLaunchdAsset = "launchd/" + statuslineLaunchdLabel + ".plist"
)

var statuslineService = stampedService{
	unit: statuslineUnitName, record: "statusline-service.sha256", word: "the status-line daemon", followsBuild: true,
}

func (installer *engine) statuslineLaunchAgentPath() string {
	return filepath.Join(paths.LaunchAgentsDir(installer.options.Home), statuslineLaunchdLabel+".plist")
}

// wireStatuslineLaunchAgent installs the macOS half. A moved plist reloads the
// job; a new binary behind an unmoved plist asks nothing of launchd, since the
// daemon goes on as it by itself.
func (installer *engine) wireStatuslineLaunchAgent(ctx context.Context) error {
	path := installer.statuslineLaunchAgentPath()
	installer.say("launchd status-line source agent -> %s", path)
	template, err := readAsset(statuslineLaunchdAsset)
	if err != nil {
		return fmt.Errorf("read embedded status-line launch agent: %w", err)
	}
	if err := installer.ensureAgentLauncher(); err != nil {
		return err
	}
	wanted, err := renderLaunchAgentTemplate(template, installer.options.Home)
	if err == nil {
		wanted, err = renderServiceEnv(wanted, installer.options.Home)
	}
	if err != nil {
		return fmt.Errorf("render status-line launch agent: %w", err)
	}
	stamp, err := installer.serviceStamp(statuslineService, wanted)
	if err != nil {
		return err
	}
	plistChanged, err := installer.writeLaunchAgent(path, wanted)
	if err != nil {
		return err
	}
	// An earlier install may have written this plist and failed to load it.
	plistChanged = plistChanged || stamp.definitionStale
	if installer.apply {
		if err := installer.reloadLaunchAgentWithLabel(ctx, path, statuslineLaunchdLabel, plistChanged); err != nil {
			return err
		}
	}
	if !stamp.stale {
		return nil
	}
	return installer.recordServiceStamp(statuslineService, stamp)
}

func (installer *engine) unwireStatuslineLaunchAgent(ctx context.Context) error {
	path := installer.statuslineLaunchAgentPath()
	return installer.retirePresentLaunchAgent(ctx, path, statuslineLaunchdLabel, "remove "+path)
}
