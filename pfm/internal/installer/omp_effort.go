package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
)

const (
	ompEffortAsset    = "omp/professor-effort.ts"
	ompCacheAsset     = "omp/professor-cache.ts"
	ompHarvesterAsset = "omp/professor-harvester.ts" // registers nothing on a machine without harvester's binary
	ompArtifactsAsset = "omp/professor-artifacts.ts" // registers nothing on a machine without claude
	ompHandoffAsset   = "omp/professor-handoff.ts"
	ompNewchatAsset   = "omp/professor-newchat.ts"   // needs professor-handoff.ts, professor-reload.ts and professor-ui.ts beside it
	ompCrosschatAsset = "omp/professor-crosschat.ts" // does nothing on a machine without crosschat's binary
	ompMouseAsset     = "omp/professor-mouse.ts"     // needs professor-ui.ts beside it; does nothing on an omp whose parts differ
	ompReloadAsset    = "omp/professor-reload.ts"
)

// ompEffortCap lets a parent grant a sub-agent more effort than its own, which
// omp otherwise lowers to the parent's level.
var ompEffortCap = ompDefault{"task.capEffortAtParent", ompFalse}

// ompDefault is one omp setting install fills where the user set none.
type ompDefault struct{ key, value string }

// wireOMPEffort stages the effort switch and the setting its grants need.
func (installer *engine) wireOMPEffort(ctx context.Context, home string) error {
	if err := installer.wireOMPDefault(ctx, home, ompEffortCap); err != nil {
		return err
	}
	return installer.wireOMPExtension(home, ompEffortAsset)
}

// wireOMPExtension stages one embedded extension, or removes it on uninstall.
func (installer *engine) wireOMPExtension(home, asset string) error {
	path := filepath.Join(home, "extensions", filepath.Base(asset))
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp extension %s: %w", path, err)
	}
	exists := err == nil
	if installer.options.Mode == ModeUninstall {
		if !exists {
			return nil
		}
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	}
	want, err := readAsset(asset)
	if err != nil {
		return fmt.Errorf("read embedded asset %s: %w", asset, err)
	}
	if exists && bytes.Equal(current, want) {
		installer.ok(path)
		return nil
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}

// wireOMPDefault sets one setting where the user set no value of their own, an
// empty map included; uninstall resets it while it still holds install's.
func (installer *engine) wireOMPDefault(ctx context.Context, home string, setting ompDefault) error {
	set, err := installer.ompSettings(ctx, home)
	if err != nil {
		return err
	}
	current, chosen := set[setting.key]
	ours := chosen && sameOMPValue(current, setting.value)
	verb, args := "set", []string{ompConfig, "set", setting.key, setting.value}
	if installer.options.Mode == ModeUninstall {
		if !ours {
			return nil
		}
		verb, args = "reset", []string{ompConfig, "reset", setting.key}
	} else if chosen {
		if ours {
			installer.ok(fmt.Sprintf("omp %s in %s", setting.key, home))
		} else {
			installer.skip(fmt.Sprintf("omp %s in %s: keeping your own value", setting.key, home))
		}
		return nil
	}
	return installer.change(fmt.Sprintf("%s omp %s in %s", verb, setting.key, home), func() error {
		_, err := installer.omp(ctx, home, args...)
		return err
	})
}
