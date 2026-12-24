package installer

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// harvesterPlugin is the plugin whose launcher runs {harvester
// home}/bin/{version}/harvester behind the stable link bin/harvester, and whose
// per-user daemon outlives every chat: pluginServices swaps it.
const harvesterPlugin = "harvester"

// harvesterBinaryPath is where the harvester launcher runs version from.
func harvesterBinaryPath(env paths.Env, home, version string) (string, error) {
	root := env.Get("HARVESTER_HOME")
	switch {
	case root == "" && home == "":
		return "", errors.New("harvester home unresolved: HARVESTER_HOME and the home dir are unset")
	case root == "":
		root = filepath.Join(home, ".local", "share", harvesterPlugin)
	case !filepath.IsAbs(root):
		return "", fmt.Errorf("HARVESTER_HOME must be absolute, as harvester's launcher requires: %q", root)
	}
	return filepath.Join(root, "bin", version, harvesterPlugin), nil
}

// harvesterLock is the launcher's install lock, {harvester home}/.install.lock.
func harvesterLock(binary string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(binary))), ".install.lock")
}
