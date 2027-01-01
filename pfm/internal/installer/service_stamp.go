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
)

// A long-running service must never stay on old code, and an unchanged install must restart
// nothing. So install records the digests of what the running one was started
// from (the service definition and, unless the daemon follows the build by
// itself, the installed pfm binary) and restarts a running daemon only when
// that record differs. The record is written only once
// no daemon is left on old code, so a restart or a reload that could not be done
// is retried by the next install.
type stampedService struct {
	unit   string // its systemd unit
	record string // the record's file name
	word   string // what messages call it
	// followsBuild marks a daemon that goes on as a newly installed binary by
	// itself: its record holds the definition's digest alone.
	followsBuild bool
}

func (installer *engine) serviceStampPath(service stampedService) string {
	return filepath.Join(installer.managedRoot, service.record)
}

// serviceStamp is what a service must be started from, as recorded.
type serviceStamp struct {
	text string // "{definition digest} {binary digest}", or the first alone (stampedService.followsBuild)
	// stale is that it differs from the record; definitionStale, that the
	// definition does: the manager may still hold the old one.
	stale, definitionStale bool
}

// serviceStamp digests definition and, for a service that does not follow the
// build by itself, the installed binary.
func (installer *engine) serviceStamp(service stampedService, definition []byte) (serviceStamp, error) {
	definitionSum := sha256.Sum256(definition)
	definitionDigest := hex.EncodeToString(definitionSum[:])
	text := definitionDigest
	if !service.followsBuild {
		binaryDigest, err := installer.installedBinaryDigest(service)
		if err != nil {
			return serviceStamp{}, err
		}
		text += " " + binaryDigest
	}
	body, err := os.ReadFile(installer.serviceStampPath(service))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return serviceStamp{}, fmt.Errorf("read %s's record: %w", service.word, err)
	}
	recorded := string(body)
	recordedDefinition, _, _ := strings.Cut(recorded, " ")
	if service.followsBuild {
		recorded = recordedDefinition // an earlier install recorded the binary too
	}
	return serviceStamp{
		text: text, stale: recorded != text, definitionStale: recordedDefinition != definitionDigest,
	}, nil
}

// installedBinaryDigest digests the pfm binary service runs. One not there yet
// counts as empty; one that cannot be read is an error, never "unchanged".
func (installer *engine) installedBinaryDigest(service stampedService) (string, error) {
	digest := sha256.New()
	path := filepath.Join(installer.options.Home, ".local", "bin", "pfm")
	binary, err := os.Open(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", fmt.Errorf("read the pfm binary %s runs: %w", service.word, err)
	default:
		_, err = io.Copy(digest, binary)
		if err = errors.Join(err, binary.Close()); err != nil {
			return "", fmt.Errorf("read the pfm binary %s %s runs: %w", path, service.word, err)
		}
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func (installer *engine) recordServiceStamp(service stampedService, stamp serviceStamp) error {
	if !installer.apply {
		return nil
	}
	if err := os.MkdirAll(installer.managedRoot, 0o755); err != nil {
		return fmt.Errorf("record %s's build: %w", service.word, err)
	}
	if err := atomicfile.Write(installer.serviceStampPath(service), []byte(stamp.text), 0o644); err != nil {
		return fmt.Errorf("record %s's build: %w", service.word, err)
	}
	return nil
}

func (installer *engine) removeServiceStamp(service stampedService) error {
	path := installer.serviceStampPath(service)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return installer.change("remove "+path, func() error { return os.Remove(path) })
}

// planServiceUnit runs before the units are enabled and returns the refresh
// to run after them: only a daemon that was running then can be on what changed,
// since enable --now starts a stopped one on the new build. A state that cannot
// be read counts as running.
func (installer *engine) planServiceUnit(ctx context.Context, service stampedService) func(context.Context) error {
	failed := func(err error) func(context.Context) error {
		return func(context.Context) error { return err }
	}
	definition, err := readAsset("systemd/" + service.unit)
	if err == nil {
		definition, err = renderServiceEnv(definition, installer.options.Home)
	}
	if err != nil {
		return failed(fmt.Errorf("render embedded asset %s: %w", service.unit, err))
	}
	stamp, err := installer.serviceStamp(service, definition)
	if err != nil {
		return failed(err)
	}
	running := false
	if stamp.stale {
		state, err := fleetUnitState(ctx, installer.options.Runner, service.unit)
		active, known := unitStateRunning(state)
		running = err != nil || !known || active
	}
	return func(ctx context.Context) error {
		if !stamp.stale {
			return nil
		}
		return installer.refreshServiceUnit(ctx, service, stamp, running)
	}
}

// refreshServiceUnit restarts a daemon left on old code, verifies it came
// back, and records what it now runs. With no user manager to ask, nothing is
// recorded.
func (installer *engine) refreshServiceUnit(
	ctx context.Context, service stampedService, stamp serviceStamp, running bool,
) error {
	if !installer.userManagerAvailable(ctx) {
		return nil
	}
	if running {
		restart := "systemctl --user restart " + service.unit
		if err := installer.change(restart, func() error {
			// An install that wrote the unit with no manager to ask reloaded nothing.
			if err := installer.userSystemctl(ctx, "daemon-reload").Err(); err != nil {
				return fmt.Errorf("systemctl --user daemon-reload: %w", err)
			}
			if err := installer.userSystemctl(ctx, "restart", service.unit).Err(); err != nil {
				return fmt.Errorf("%s: %w", restart, err)
			}
			installer.pause(fleetUnitSettle)
			return verifyFleetUnitsActive(ctx, installer.options.Runner, []string{service.unit})
		}); err != nil {
			return installer.fail(err)
		}
	}
	return installer.recordServiceStamp(service, stamp)
}

// stampedServices are the units install restarts when their record differs, those the config wants.
func (installer *engine) stampedServices() []stampedService {
	services := []stampedService{statuslineService}
	if installer.unitWanted(chatMemoryUnitName) {
		services = append(services, chatMemoryService)
	}
	return services
}

func (installer *engine) stampedUnits() []string {
	var units []string
	for _, service := range installer.stampedServices() {
		units = append(units, service.unit)
	}
	return units
}

// planServiceUnits is planServiceUnit for each of them.
func (installer *engine) planServiceUnits(ctx context.Context) func(context.Context) error {
	var refreshes []func(context.Context) error
	for _, service := range installer.stampedServices() {
		refreshes = append(refreshes, installer.planServiceUnit(ctx, service))
	}
	return func(ctx context.Context) error {
		var faults []error
		for _, refresh := range refreshes {
			faults = append(faults, refresh(ctx))
		}
		return errors.Join(faults...)
	}
}
