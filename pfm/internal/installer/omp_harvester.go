package installer

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	harvesterOMPRow = "harvester in omp: "
	// ompHarvesterExtension is harvester's omp/index.ts in an omp home.
	ompHarvesterExtension = "professor-harvester.ts"
	// ompHarvesterMark says which generated agents of an omp home are harvester's.
	ompHarvesterMark = ompFileMark + "harvester's omp/agents/"
)

// wireOMPHarvester copies what the harvester plugin holds for omp, omp/index.ts
// and omp/agents/, into every omp home: omp reads an extension it finds there,
// but no agents beside it. A plugin that is gone takes its files along, and one
// from before omp/ existed leaves what is there. An agent file the user wrote is
// kept.
func (installer *engine) wireOMPHarvester() error {
	homes := installer.ompHomesPresent()
	if len(homes) == 0 {
		return nil
	}
	var extension []byte
	agents := map[string][]byte{}
	if installer.options.Mode != ModeUninstall {
		root, err := installer.enabledPluginFolder(harvesterPlugin)
		if err != nil {
			return installer.fail(
				fmt.Errorf("%scannot tell which harvester Claude Code runs: %w", harvesterOMPRow, err),
			)
		}
		planned := slices.ContainsFunc(installer.options.ClaudePlugins, func(plugin pfmconfig.ClaudePlugin) bool {
			return plugin.Name() == harvesterPlugin
		})
		if root == "" && planned {
			installer.skip(harvesterOMPRow + "the plugin is not installed in Claude Code yet")
			return nil
		}
		if root != "" {
			extension, agents, err = readHarvesterOMP(filepath.Join(root, pfmengine.MustLookup(pfmengine.OMP).LongName))
			if errors.Is(err, fs.ErrNotExist) {
				installer.skip(harvesterOMPRow + "the installed harvester has nothing for omp; a later version does")
				return nil
			}
			if err != nil {
				return installer.fail(fmt.Errorf("%s%w", harvesterOMPRow, err))
			}
		}
	}
	var failed error
	for _, home := range homes {
		failed = errors.Join(
			failed,
			installer.convergeOMPFile(filepath.Join(home, "extensions", ompHarvesterExtension), "", extension),
			installer.wireHarvesterOMPAgents(filepath.Join(home, "agents"), agents),
		)
	}
	return failed
}

// wireHarvesterOMPAgents writes agents, by file name, into folder and removes
// the ones an earlier harvester had.
func (installer *engine) wireHarvesterOMPAgents(folder string, agents map[string][]byte) error {
	var failed error
	names := make([]string, 0, len(agents))
	for name := range agents {
		names = append(names, name)
	}
	present, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read omp agents: %w", err)
	}
	for _, entry := range present {
		if filepath.Ext(entry.Name()) != ".md" || agents[entry.Name()] != nil {
			continue
		}
		content, err := os.ReadFile(filepath.Join(folder, entry.Name()))
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("read omp agent: %w", err))
		} else if bytes.Contains(content, []byte(ompHarvesterMark)) {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	for _, name := range names {
		failed = errors.Join(
			failed,
			installer.convergeOMPFile(filepath.Join(folder, name), ompHarvesterMark, agents[name]),
		)
	}
	return failed
}

// readHarvesterOMP is the extension and the marked agents in folder, a
// harvester plugin's omp/; fs.ErrNotExist where the plugin has no extension.
func readHarvesterOMP(folder string) (extension []byte, agents map[string][]byte, err error) {
	if extension, err = os.ReadFile(filepath.Join(folder, "index.ts")); err != nil {
		return nil, nil, err
	}
	paths, err := filepath.Glob(filepath.Join(folder, "agents", "*.md"))
	if err != nil {
		return nil, nil, err
	}
	agents = make(map[string][]byte, len(paths))
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			// Not ErrNotExist: the plugin has files for omp, one of them unreadable.
			return nil, nil, fmt.Errorf("read harvester's omp agent: %s", err.Error())
		}
		rest, opened := strings.CutPrefix(string(content), "---\n")
		if !opened {
			return nil, nil, fmt.Errorf("%s has no frontmatter", path)
		}
		name := filepath.Base(path)
		agents[name] = []byte("---\n" + ompHarvesterMark + name + " by pfm install; edit it there\n" + rest)
	}
	return extension, agents, nil
}

// enabledPluginFolder is the folder of plugin name in the first Claude config
// dir that has it enabled and installed, empty when none has. A record that
// could not be read is an error only then.
func (installer *engine) enabledPluginFolder(name string) (string, error) {
	var failed error
	for _, dir := range installer.claudePluginDirs() {
		roots, err := claudeplugin.Roots(dir, name)
		failed = errors.Join(failed, err)
		for _, root := range roots {
			if root.Dir != "" {
				return root.Dir, nil
			}
		}
	}
	return "", failed
}
