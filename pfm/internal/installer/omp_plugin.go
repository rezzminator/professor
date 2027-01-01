package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	ompLoaderMark = "// Written by `pfm install`.\n"
	// The embedded crosschat extension had the same name as its new loader.
	ompOldCrosschatMark = "// Installed by `pfm install` as {omp home}/extensions/professor-crosschat.ts; edit the\n" +
		"// source in the Professor clone (pfm/internal/installer/assets/omp/), never the copy.\n"
)

type ompPlugin struct {
	name          string
	olderFiles    []string
	olderCopyBase string
	olderLoader   string // ownership mark if the loader itself replaces an older extension
}

var ompPlugins = []ompPlugin{
	{name: "crosschat", olderLoader: ompOldCrosschatMark},
	{name: "engine-sync", olderFiles: []string{"professor-rules.ts"}},
	{name: "handoff-compaction", olderFiles: []string{"professor-handoff.ts"}, olderCopyBase: "professor-handoff"},
	{name: professorPluginName, olderFiles: []string{
		"professor-agents.ts", "professor-artifacts.ts", "professor-cache.ts", "professor-commands.ts",
		"professor-mouse.ts", "professor-newchat.ts", "professor-plugin.ts", "professor-prompt.ts",
		"professor-reload.ts", "professor-ui.ts", "professor-web.ts",
	}},
	{name: "thinking-harder", olderFiles: []string{"professor-effort.ts"}},
}

// wireOMPPlugins stages the parts Claude Code's enabled plugins ship for omp.
func (installer *engine) wireOMPPlugins() error {
	homes := OMPExtensionHomes(installer.ompHomesPresent())
	if len(homes) == 0 {
		return nil
	}
	var failed error
	for _, plugin := range ompPlugins {
		row := plugin.name + " in omp: "
		folder, keep, err := installer.ompPluginFolder(plugin.name, row)
		if err != nil || keep {
			failed = errors.Join(failed, err)
			continue
		}
		var part *ompPluginPart
		if folder != "" {
			part, err = readOMPPluginPart(filepath.Dir(folder))
			switch {
			case err != nil:
				failed = errors.Join(failed, installer.fail(fmt.Errorf("%s%w", row, err)))
				continue
			case part == nil:
				installer.skip(row + "the installed plugin has nothing for omp; a later version does")
				continue
			}
		}
		for _, home := range homes {
			if err := installer.wireOMPPlugin(filepath.Join(home, "extensions"), plugin, part); err != nil {
				failed = errors.Join(failed, installer.fail(fmt.Errorf("%s%w", row, err)))
			}
		}
	}
	return failed
}

func ompPluginLoader(copyName string) string {
	entry := `"./` + copyName + "/" + ompPluginEntry + `"`
	return ompLoaderMark + "export * from " + entry + ";\nexport { default } from " + entry + ";\n"
}

func (plugin ompPlugin) ownsLoader(base, current string) bool {
	if rest, ok := strings.CutPrefix(current, ompLoaderMark+`export * from "./`); ok {
		copyName, _, _ := strings.Cut(rest, "/")
		return ompPluginCopyOf(copyName, base) && current == ompPluginLoader(copyName)
	}
	return plugin.olderLoader != "" && strings.Contains(current, plugin.olderLoader)
}

// wireOMPPlugin publishes the loader only after its whole copy is usable, and
// retires the earlier files only after the switch. An interrupted install can
// reuse the copy on the next run without touching the old loader first.
func (installer *engine) wireOMPPlugin(extensions string, plugin ompPlugin, part *ompPluginPart) error {
	base := "professor-" + plugin.name
	loader := filepath.Join(extensions, base+".ts")
	current, exists, err := readOMPLoader(loader)
	if err != nil {
		return fmt.Errorf("read omp loader %s: %w", loader, err)
	}
	owned := exists && plugin.ownsLoader(base, current)
	if exists && !owned {
		installer.warn(fmt.Sprintf("keep %s as it is: pfm did not write it", loader), nil)
		if part != nil {
			return nil
		}
	}
	unchanged := func() error {
		got, present, err := readOMPLoader(loader)
		if err != nil {
			return err
		}
		if present != exists || got != current {
			return fmt.Errorf("omp loader changed while installing: %s; retry", loader)
		}
		return nil
	}
	var keep string
	if part != nil {
		keep = base + "-" + part.hash
		if err := installer.stageOMPPluginCopy(filepath.Join(extensions, keep), part); err != nil {
			return err
		}
		switch want := ompPluginLoader(keep); {
		case current == want:
			installer.ok(loader)
		case !exists:
			if err := installer.change("create "+loader, func() error {
				return atomicfile.Create(loader, []byte(want), 0o644)
			}); err != nil {
				return err
			}
		default:
			if err := installer.change("rewrite "+loader, func() error {
				return atomicfile.WriteIf(loader, []byte(want), 0o644, unchanged)
			}); err != nil {
				return err
			}
		}
	} else if owned {
		if err := installer.change("remove "+loader, func() error {
			if err := unchanged(); err != nil {
				return err
			}
			return os.Remove(loader)
		}); err != nil {
			return err
		}
	}
	return installer.removeOldOMPPluginFiles(extensions, base, keep, plugin)
}

func readOMPLoader(loader string) (content string, exists bool, err error) {
	info, err := os.Lstat(loader)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return "", err == nil, err // a symlink or other non-file is not a pfm loader
	}
	contentBytes, err := os.ReadFile(loader)
	return string(contentBytes), true, err
}

func (installer *engine) removeOldOMPPluginFiles(extensions, base, keep string, plugin ompPlugin) error {
	entries, err := os.ReadDir(extensions)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("list omp extensions: %w", err)
	}
	var failed error
	for _, entry := range entries {
		name := entry.Name()
		target := filepath.Join(extensions, name)
		switch {
		case !entry.IsDir() && slices.Contains(plugin.olderFiles, name):
			failed = errors.Join(failed, installer.change("remove "+target, func() error { return os.Remove(target) }))
		case entry.IsDir() && name != keep &&
			(ompPluginCopyOf(name, base) || plugin.olderCopyBase != "" && ompPluginCopyOf(name, plugin.olderCopyBase)):
			failed = errors.Join(
				failed,
				installer.change("remove "+target, func() error { return os.RemoveAll(target) }),
			)
		}
	}
	return failed
}

// ompPluginFolder is the omp/ folder of the plugin name Claude Code has enabled, empty on uninstall or when it has
// none. keep says to leave the omp homes as they are: the plugin is planned but not installed yet.
func (installer *engine) ompPluginFolder(name, row string) (folder string, keep bool, err error) {
	if installer.options.Mode == ModeUninstall {
		return "", false, nil
	}
	root, err := installer.enabledPluginFolder(name)
	if err != nil {
		return "", false, installer.fail(fmt.Errorf("%scannot tell which %s Claude Code runs: %w", row, name, err))
	}
	if root != "" {
		return filepath.Join(root, pfmengine.MustLookup(pfmengine.OMP).LongName), false, nil
	}
	if slices.ContainsFunc(installer.options.ClaudePlugins, func(plugin pfmconfig.ClaudePlugin) bool {
		return plugin.Name() == name
	}) {
		installer.skip(row + "the plugin is not installed in Claude Code yet")
		return "", true, nil
	}
	return "", false, nil
}
