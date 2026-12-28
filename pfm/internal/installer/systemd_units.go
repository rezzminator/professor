package installer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

var unitNames = []string{
	nameSyncPathUnit,
	"pfm-name-sync.service",
	nameSyncTimerUnit,
	scheduleServiceUnit,
	scheduleTimerUnit,
	statuslineUnitName,
}

const (
	mcpUnitName         = "pfm-mcp.service"
	systemdDefaultWants = "default.target.wants"
	systemdTimerWants   = "timers.target.wants"
)

// optionalUnitNames are the units a config key turns on (unitWanted).
var optionalUnitNames = []string{mcpUnitName, chatMemoryUnitName}

func (installer *engine) unitWanted(name string) bool {
	switch name {
	case mcpUnitName:
		return installer.options.MCPEnabled[chatName]
	case chatMemoryUnitName:
		return installer.options.ChatMemoryLimitGB > 0
	default:
		return true
	}
}

// retiredUnitNames are the units pfm renamed away from (the retired lists'
// units). A failed read is deferred once by Run.
func (installer *engine) retiredUnitNames() []string {
	lists, _ := installer.retiredLists()
	return lists.Units
}

var unitEnablements = []struct {
	unit  string
	wants string
}{
	{unit: nameSyncPathUnit, wants: systemdDefaultWants},
	{unit: nameSyncTimerUnit, wants: systemdTimerWants},
	{unit: scheduleTimerUnit, wants: systemdTimerWants},
	{unit: mcpUnitName, wants: systemdDefaultWants},
	{unit: statuslineUnitName, wants: systemdDefaultWants},
	{unit: chatMemoryUnitName, wants: systemdDefaultWants},
}

// retireRenamedUnits disables each unit pfm renamed away from (a unit file in
// directory or one the manager still knows) and unlinks its file, reporting
// whether a file was removed. Install and uninstall both retire them.
func (installer *engine) retireRenamedUnits(
	ctx context.Context,
	directory string,
	managerAvailable bool,
) (bool, error) {
	changed := false
	for _, name := range installer.retiredUnitNames() {
		target := filepath.Join(directory, name)
		_, statErr := os.Lstat(target)
		if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
			return changed, fmt.Errorf("inspect retired unit %s: %w", target, statErr)
		}
		known := statErr == nil
		if managerAvailable && !known {
			known = installer.unitKnown(ctx, name)
		}
		if !known {
			continue
		}
		if managerAvailable && installer.apply {
			installer.runSystemctl(ctx, "disable", "--now", name)
			installer.runSystemctl(ctx, "reset-failed", name)
		}
		if statErr == nil {
			if err := installer.retire(target, "superseded by a renamed pfm unit"); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}

func (installer *engine) wireUnits(ctx context.Context) (bool, error) {
	directory := paths.SystemdUserDir(installer.options.Home)
	installer.say("systemd user units -> %s", directory)
	managerAvailable := installer.userManagerAvailable(ctx)
	changed := false
	enablementChanged, err := installer.retireUnitEnablements(directory, installer.retiredUnitNames())
	if err != nil {
		return false, err
	}
	changed = changed || enablementChanged
	retiredChanged, err := installer.retireRenamedUnits(ctx, directory, managerAvailable)
	if err != nil {
		return false, err
	}
	changed = changed || retiredChanged
	managedNames := append([]string(nil), unitNames...)
	for _, name := range optionalUnitNames {
		if installer.unitWanted(name) {
			managedNames = append(managedNames, name)
			continue
		}
		target := filepath.Join(directory, name)
		if _, err := os.Lstat(target); err == nil {
			if managerAvailable && installer.apply {
				installer.runSystemctl(ctx, "disable", "--now", name)
			}
			if name == chatMemoryUnitName && !installer.dropChatMemory(ctx) {
				continue
			}
			if err := installer.unlinkOne(target); err != nil {
				return false, err
			}
			changed = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	for _, name := range managedNames {
		source := filepath.Join(installer.managedRoot, "systemd", name)
		target := filepath.Join(directory, name)
		linkChanged, err := installer.ensureLink(source, target)
		if err != nil {
			return false, err
		}
		changed = changed || linkChanged
	}
	for _, enablement := range unitEnablements {
		source := filepath.Join(directory, enablement.unit)
		target := filepath.Join(directory, enablement.wants, enablement.unit)
		if !installer.unitWanted(enablement.unit) {
			info, err := os.Lstat(target)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, err
			}
			if info.Mode()&os.ModeSymlink == 0 {
				installer.skip("unexpected non-symlink enablement left untouched: " + target)
				continue
			}
			if err := installer.change("remove "+target, func() error {
				return os.Remove(target)
			}); err != nil {
				return false, err
			}
			changed = true
			continue
		}
		linkChanged, err := installer.ensureLink(source, target)
		if err != nil {
			return false, err
		}
		changed = changed || linkChanged
	}
	if !managerAvailable {
		installer.skip("systemd --user unavailable; units are staged and enabled for next login but not started now")
	}
	installer.say("")
	return changed, nil
}

func (installer *engine) retireUnitEnablements(directory string, names []string) (bool, error) {
	changed := false
	for _, wants := range []string{systemdDefaultWants, systemdTimerWants} {
		for _, name := range names {
			target := filepath.Join(directory, wants, name)
			info, err := os.Lstat(target)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return false, fmt.Errorf("inspect retired enablement %s: %w", target, err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				installer.skip("unexpected non-symlink retired enablement left untouched: " + target)
				continue
			}
			if err := installer.retire(target, "superseded systemd enablement"); err != nil {
				return false, err
			}
			changed = true
		}
	}
	return changed, nil
}

// reloadUnits starts and enables the units; the manager rereads its files only
// when one changed.
func (installer *engine) reloadUnits(ctx context.Context, changed bool) {
	if !installer.apply || !installer.userManagerAvailable(ctx) {
		return
	}
	if changed {
		installer.runSystemctl(ctx, "daemon-reload")
	}
	enablements := [][]string{{nameSyncPathUnit, nameSyncTimerUnit, scheduleTimerUnit}, {statuslineUnitName}}
	for _, name := range optionalUnitNames {
		if installer.unitWanted(name) {
			enablements = append(enablements, []string{name})
		}
	}
	for _, units := range enablements {
		args := append([]string{"enable", "--now"}, units...)
		if err := installer.userSystemctl(ctx, args...).Err(); err != nil {
			installer.deferFailure(installer.fail(
				fmt.Errorf("systemctl --user enable --now %s: %w", strings.Join(units, " "), err),
			))
		}
	}
	// Enabling a timer is not evidence that it is ticking. A silent failed
	// start would strand every due wake until another install repaired it.
	state, err := fleetUnitState(ctx, installer.options.Runner, scheduleTimerUnit)
	if err != nil {
		installer.deferFailure(installer.fail(fmt.Errorf("verify schedule timer after enable --now: %w", err)))
	} else if state != unitStateActive {
		installer.deferFailure(installer.fail(fmt.Errorf(
			"schedule timer %s is %s after enable --now; due wakes will not run", scheduleTimerUnit, state,
		)))
	}
}
