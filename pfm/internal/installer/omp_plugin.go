package installer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	professorPlugin = "professor"
	professorOMPRow = "professor plugin in omp: "
	// ompProfessorExtension is the professor plugin's omp/index.ts in an omp home.
	ompProfessorExtension = "professor-plugin.ts"
)

// wireOMPProfessor copies the professor plugin's extension for omp, omp/index.ts, into every omp home. A plugin that
// is gone takes it along, and one from before omp/ existed leaves what is there.
func (installer *engine) wireOMPProfessor() error {
	homes := installer.ompHomesPresent()
	if len(homes) == 0 {
		return nil
	}
	folder, keep, err := installer.ompPluginFolder(professorPlugin, professorOMPRow)
	if err != nil || keep {
		return err
	}
	var extension []byte
	if folder != "" {
		extension, err = os.ReadFile(filepath.Join(folder, "index.ts"))
		if errors.Is(err, fs.ErrNotExist) {
			installer.skip(professorOMPRow + "the installed plugin has nothing for omp; a later version does")
			return nil
		}
		if err != nil {
			return installer.fail(fmt.Errorf("%s%w", professorOMPRow, err))
		}
	}
	var failed error
	for _, home := range homes {
		failed = errors.Join(
			failed, installer.convergeOMPFile(filepath.Join(home, "extensions", ompProfessorExtension), "", extension),
		)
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
