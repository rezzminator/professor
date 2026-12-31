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
	ompUIAsset        = "omp/professor-ui.ts"
	ompEffortAsset    = "omp/professor-effort.ts"
	ompCacheAsset     = "omp/professor-cache.ts"
	ompHarvesterAsset = "omp/professor-harvester.ts" // registers nothing on a machine without harvester's binary
	ompArtifactsAsset = "omp/professor-artifacts.ts" // registers nothing on a machine without claude
	ompNewchatAsset   = "omp/professor-newchat.ts"   // needs ompHandoffLoader, professor-reload.ts and professor-ui.ts beside it
	ompCrosschatAsset = "omp/professor-crosschat.ts" // does nothing on a machine without crosschat's binary
	ompMouseAsset     = "omp/professor-mouse.ts"     // needs professor-ui.ts beside it; does nothing on an omp whose parts differ
	ompReloadAsset    = "omp/professor-reload.ts"
	ompAgentsAsset    = "omp/professor-agents.ts"
	ompCommandsAsset  = "omp/professor-commands.ts"
)

// wireOMPUI puts omp's settings and Professor's status lines, effort switch,
// harvester's and artifact tools, handoff compaction, mouse selection, the
// reload, /handoff, the agent cap and commands into every omp home in use, or
// takes them back on uninstall. Only the switch, the tools and the cap reach the
// model on their own, the first two with the text their TEXT holds, the cap with
// its one refusal: the status lines only draw and open an agent the user picked,
// and a command's text is sent when the user types it.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	failed := installer.wireOMPSettings(ctx)
	homes := installer.ompHomesPresent()
	var handoff *ompHandoffPart
	if len(homes) != 0 && installer.options.Mode != ModeUninstall {
		handoff = installer.ompHandoffSource(ctx)
	}
	for _, home := range homes {
		for _, asset := range []string{
			ompUIAsset, ompEffortAsset, ompHarvesterAsset, ompArtifactsAsset, ompCacheAsset, ompCrosschatAsset,
			ompMouseAsset, ompReloadAsset, ompAgentsAsset, ompCommandsAsset,
		} {
			failed = errors.Join(failed, installer.wireOMPExtension(home, asset))
		}
		failed = errors.Join(failed, installer.wireOMPHandoff(home, handoff), installer.wireOMPCommands(home))
	}
	return failed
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
