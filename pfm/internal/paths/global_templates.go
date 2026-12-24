package paths

import "path/filepath"

// GlobalScriptsDir is the directory in the given clone whose scripts pfm
// install links into the Claude store.
func GlobalScriptsDir(repo string) string {
	return filepath.Join(GlobalTemplatesDir(repo), "scripts")
}

// GlobalTemplatesDir is the machine-global tier of the given clone.
func GlobalTemplatesDir(repo string) string {
	return filepath.Join(repo, "templates", "global")
}
