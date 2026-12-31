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
	ompArtifactsAsset = "omp/professor-artifacts.ts" // registers nothing on a machine without claude
	ompNewchatAsset   = "omp/professor-newchat.ts"   // needs ompHandoffLoader, professor-reload.ts and professor-ui.ts beside it
	ompCrosschatAsset = "omp/professor-crosschat.ts" // does nothing on a machine without crosschat's binary
	ompMouseAsset     = "omp/professor-mouse.ts"     // needs professor-ui.ts beside it; does nothing on an omp whose parts differ
	ompReloadAsset    = "omp/professor-reload.ts"
	ompAgentsAsset    = "omp/professor-agents.ts"
	ompCommandsAsset  = "omp/professor-commands.ts"
	ompRulesAsset     = "omp/professor-rules.ts"
	ompWebAsset       = "omp/professor-web.ts"
	ompPromptAsset    = "omp/professor-prompt.ts" // cuts what ompTemplateAsset does not reach
	ompTemplateAsset  = "omp/SYSTEM_TEMPLATE.md"
	ompTemplateMark   = "{# pfm-owned." // in the template alone: one without it is the user's
)

// wireOMPUI puts omp's settings and Professor's status lines, effort switch,
// artifact tool, handoff compaction, mouse selection, the reload, /handoff, the
// agent cap, commands, the project's rules, the web guard and the shortened prompt into every omp
// home in use, or takes them back on uninstall. The prompt is omp's own words cut down. Of the rest, only the switch, the tools, the cap and the rules reach
// the model on their own, the first two with the text their TEXT holds, the cap
// with its one refusal, the rules with their own words: the status lines only draw
// and open an agent the user picked, and a command's text is sent when the user
// types it.
func (installer *engine) wireOMPUI(ctx context.Context) error {
	failed := installer.wireOMPSettings(ctx)
	homes := installer.ompHomesPresent()
	var handoff *ompHandoffPart
	if len(homes) != 0 && installer.options.Mode != ModeUninstall {
		handoff = installer.ompHandoffSource(ctx)
	}
	for _, home := range homes {
		for _, asset := range []string{
			ompUIAsset, ompEffortAsset, ompArtifactsAsset, ompCacheAsset, ompCrosschatAsset,
			ompMouseAsset, ompReloadAsset, ompAgentsAsset, ompCommandsAsset, ompRulesAsset, ompWebAsset,
			ompPromptAsset,
		} {
			failed = errors.Join(failed, installer.wireOMPExtension(home, asset))
		}
		failed = errors.Join(
			failed,
			installer.wireOMPTemplate(home),
			installer.wireOMPHandoff(home, handoff),
			installer.wireOMPCommands(home),
		)
	}
	return failed
}

// wireOMPExtension stages one embedded extension, or removes it on uninstall.
func (installer *engine) wireOMPExtension(home, asset string) error {
	path := filepath.Join(home, "extensions", filepath.Base(asset))
	if installer.options.Mode == ModeUninstall {
		return installer.convergeOMPFile(path, "", nil)
	}
	want, err := readAsset(asset)
	if err != nil {
		return fmt.Errorf("read embedded asset %s: %w", asset, err)
	}
	return installer.convergeOMPFile(path, "", want)
}

// wireOMPTemplate puts the prompt omp builds its own from into home, or removes it on uninstall.
func (installer *engine) wireOMPTemplate(home string) error {
	path := filepath.Join(home, filepath.Base(ompTemplateAsset))
	if installer.options.Mode == ModeUninstall {
		return installer.convergeOMPFile(path, ompTemplateMark, nil)
	}
	want, err := readAsset(ompTemplateAsset)
	if err != nil {
		return fmt.Errorf("read embedded asset %s: %w", ompTemplateAsset, err)
	}
	return installer.convergeOMPFile(path, ompTemplateMark, want)
}

// convergeOMPFile brings path, a file of an omp home, to want, or removes it
// when want is nil. With mark, a file that does not hold it is the user's and kept.
func (installer *engine) convergeOMPFile(path, mark string, want []byte) error {
	current, err := os.ReadFile(path)
	exists := err == nil
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("read omp file %s: %w", path, err)
	case exists && !bytes.Contains(current, []byte(mark)):
		installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", path), nil)
		return nil
	case want == nil && !exists:
		return nil
	case want == nil:
		return installer.change("remove "+path, func() error { return os.Remove(path) })
	case exists && bytes.Equal(current, want):
		installer.ok(path)
		return nil
	}
	return installer.change(changeDescription(path, exists), func() error {
		return atomicfile.Write(path, want, 0o644)
	})
}
