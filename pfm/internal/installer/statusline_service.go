package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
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

// The daemon must never stay on old code, and an unchanged install must restart
// nothing. So install records the digests of what the running daemon was started
// from (the service definition and the installed pfm binary) and restarts a
// running daemon only when that record differs. The record is written only once
// no daemon is left on old code, so a restart or a reload that could not be done
// is retried by the next install.
func (installer *engine) statuslineStampPath() string {
	return filepath.Join(installer.managedRoot, "statusline-service.sha256")
}

// statuslineStamp is what the daemon must be started from, as recorded.
type statuslineStamp struct {
	text string // "{definition digest} {binary digest}"
	// stale is that it differs from the record; definitionStale, that the
	// definition does: the manager may still hold the old one.
	stale, definitionStale bool
}

// statuslineStamp digests definition and the installed binary. A binary not
// there yet counts as empty; one that cannot be read is an error, never
// "unchanged".
func (installer *engine) statuslineStamp(definition []byte) (statuslineStamp, error) {
	definitionSum := sha256.Sum256(definition)
	definitionDigest := hex.EncodeToString(definitionSum[:])
	digest := sha256.New()
	path := filepath.Join(installer.options.Home, ".local", "bin", "pfm")
	binary, err := os.Open(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return statuslineStamp{}, fmt.Errorf("read the pfm binary the status-line daemon runs: %w", err)
	default:
		_, err = io.Copy(digest, binary)
		if err = errors.Join(err, binary.Close()); err != nil {
			return statuslineStamp{}, fmt.Errorf("read the pfm binary %s the status-line daemon runs: %w", path, err)
		}
	}
	recorded, err := os.ReadFile(installer.statuslineStampPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return statuslineStamp{}, fmt.Errorf("read the status-line daemon's record: %w", err)
	}
	text := definitionDigest + " " + hex.EncodeToString(digest.Sum(nil))
	recordedDefinition, _, _ := strings.Cut(string(recorded), " ")
	return statuslineStamp{
		text: text, stale: string(recorded) != text, definitionStale: recordedDefinition != definitionDigest,
	}, nil
}

func (installer *engine) recordStatuslineStamp(stamp statuslineStamp) error {
	if !installer.apply {
		return nil
	}
	if err := os.MkdirAll(installer.managedRoot, 0o755); err != nil {
		return fmt.Errorf("record the status-line daemon's build: %w", err)
	}
	if err := atomicfile.Write(installer.statuslineStampPath(), []byte(stamp.text), 0o644); err != nil {
		return fmt.Errorf("record the status-line daemon's build: %w", err)
	}
	return nil
}

func (installer *engine) removeStatuslineStamp() error {
	path := installer.statuslineStampPath()
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return installer.change("remove "+path, func() error { return os.Remove(path) })
}

// planStatuslineUnit runs before the units are enabled and returns the refresh
// to run after them: only a daemon that was running then can be on old code,
// since enable --now starts a stopped one on the new build. A state that cannot
// be read counts as running.
func (installer *engine) planStatuslineUnit(ctx context.Context) func(context.Context) error {
	failed := func(err error) func(context.Context) error {
		return func(context.Context) error { return err }
	}
	definition, err := readAsset("systemd/" + statuslineUnitName)
	if err == nil {
		definition, err = renderServiceEnv(definition, installer.options.Home)
	}
	if err != nil {
		return failed(fmt.Errorf("render embedded asset %s: %w", statuslineUnitName, err))
	}
	stamp, err := installer.statuslineStamp(definition)
	if err != nil {
		return failed(err)
	}
	running := false
	if stamp.stale {
		state, err := fleetUnitState(ctx, installer.options.Runner, statuslineUnitName)
		active, known := unitStateRunning(state)
		running = err != nil || !known || active
	}
	return func(ctx context.Context) error {
		if !stamp.stale {
			return nil
		}
		return installer.refreshStatuslineUnit(ctx, stamp, running)
	}
}

// refreshStatuslineUnit restarts a daemon left on old code, verifies it came
// back, and records what it now runs. With no user manager to ask, nothing is
// recorded.
func (installer *engine) refreshStatuslineUnit(ctx context.Context, stamp statuslineStamp, running bool) error {
	if !installer.userManagerAvailable(ctx) {
		return nil
	}
	if running {
		restart := "systemctl --user restart " + statuslineUnitName
		if err := installer.change(restart, func() error {
			// An install that wrote the unit with no manager to ask reloaded nothing.
			if err := installer.userSystemctl(ctx, "daemon-reload").Err(); err != nil {
				return fmt.Errorf("systemctl --user daemon-reload: %w", err)
			}
			if err := installer.userSystemctl(ctx, "restart", statuslineUnitName).Err(); err != nil {
				return fmt.Errorf("%s: %w", restart, err)
			}
			installer.pause(fleetUnitSettle)
			return verifyFleetUnitsActive(ctx, installer.options.Runner, []string{statuslineUnitName})
		}); err != nil {
			return installer.fail(err)
		}
	}
	return installer.recordStatuslineStamp(stamp)
}

func (installer *engine) statuslineLaunchAgentPath() string {
	return filepath.Join(paths.LaunchAgentsDir(installer.options.Home), statuslineLaunchdLabel+".plist")
}

// wireStatuslineLaunchAgent installs the macOS half. A moved plist reloads the
// job; a new binary behind an unmoved plist restarts the loaded job with
// kickstart, which re-registers nothing with launchd.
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
	stamp, err := installer.statuslineStamp(wanted)
	if err != nil {
		return err
	}
	plistChanged, err := installer.writeLaunchAgent(path, wanted)
	if err != nil {
		return err
	}
	// An earlier install may have written this plist and failed to load it.
	plistChanged = plistChanged || stamp.definitionStale
	launchd := installer.launchd()
	// Only a job launchd does not hold starts on the new build below; one whose state got no answer counts as running.
	restart := stamp.stale && !plistChanged && !launchd.Print(ctx, statuslineLaunchdLabel).Unknown()
	if installer.apply {
		if err := installer.reloadLaunchAgentWithLabel(ctx, path, statuslineLaunchdLabel, plistChanged); err != nil {
			return err
		}
	}
	if restart {
		kickstart := "launchctl kickstart -k " + launchd.Target(statuslineLaunchdLabel)
		if err := installer.change(kickstart, func() error {
			if err := launchd.Run(ctx, "kickstart", "-k", launchd.Target(statuslineLaunchdLabel)).Err(); err != nil {
				return fmt.Errorf("%s: %w", kickstart, err)
			}
			return nil
		}); err != nil {
			return installer.fail(err)
		}
	}
	if !stamp.stale {
		return nil
	}
	return installer.recordStatuslineStamp(stamp)
}

func (installer *engine) unwireStatuslineLaunchAgent(ctx context.Context) error {
	path := installer.statuslineLaunchAgentPath()
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return installer.retireLaunchAgent(ctx, path, statuslineLaunchdLabel, "remove "+path)
}
