package config

import (
	"fmt"
	"path/filepath"
)

// keyProjectsSearchDirs is the machine-config key listing the extra
// directories pfm install searches for Professor-adopted projects.
const keyProjectsSearchDirs = "projects.searchDirs"

// Projects is the machine config's projects block.
type Projects struct {
	// SearchDirs is projects.searchDirs: clean absolute directories whose
	// own root and each directory directly inside it pfm install checks for
	// an adopted project, beside every directory a chat ran in. Load refuses
	// a relative, unclean or repeated path.
	SearchDirs []string
}

type rawProjects struct {
	SearchDirs *[]string `json:"searchDirs,omitempty"`
}

// applyProjects validates the projects block at load.
func applyProjects(result *Config, raw *rawProjects) error {
	if raw == nil || raw.SearchDirs == nil {
		return nil
	}
	seen := map[string]bool{}
	for index, dir := range *raw.SearchDirs {
		field := ""
		switch {
		case !filepath.IsAbs(dir) || filepath.Clean(dir) != dir:
			field = "must be a clean absolute path"
		case seen[dir]:
			field = "duplicate path"
		}
		if field != "" {
			return fmt.Errorf("config %s: %s[%d] %s", result.Path, keyProjectsSearchDirs, index, field)
		}
		seen[dir] = true
	}
	result.Projects.SearchDirs = append([]string{}, (*raw.SearchDirs)...)
	result.Sources[keyProjectsSearchDirs] = SourceFile
	return nil
}

// marshalProjects writes the projects block when the file set it or it holds a directory.
func marshalProjects(config Config, value map[string]any) {
	if len(config.Projects.SearchDirs) == 0 && config.Source(keyProjectsSearchDirs) != SourceFile {
		return
	}
	dirs := config.Projects.SearchDirs
	if dirs == nil {
		dirs = []string{}
	}
	value["projects"] = map[string]any{"searchDirs": dirs}
}
