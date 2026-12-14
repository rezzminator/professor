package themesync

import (
	"errors"
	"fmt"
	"path/filepath"
)

// followerWatchPaths are the files whose change runs the follower: each
// account's settings.json by real path, each distinct real themes dir once
// and, on macOS, the global preferences, plus the client log of each themed
// Herdr session (a client start reads the shared theme). Discovery failures
// must not replace the last valid watches with a reduced set. No accounts is a valid empty set.
func followerWatchPaths(home string, darwin bool, herdrSessions []string) ([]string, error) {
	var watch []string
	seen := map[string]bool{}
	add := func(path string) {
		if !seen[path] {
			seen[path] = true
			watch = append(watch, path)
		}
	}
	settings, err := accountSettings(home)
	if err != nil && !errors.Is(err, ErrNoAccounts) {
		return nil, fmt.Errorf("themesync: discover follower watches: %w", err)
	}
	for _, path := range settings {
		add(path)
		add(themesDir(filepath.Dir(path)))
	}
	logs, err := herdrClientLogs(home, herdrSessions)
	if err != nil {
		return nil, fmt.Errorf("themesync: discover follower watches: %w", err)
	}
	for _, path := range logs {
		add(path)
	}
	if darwin {
		add(globalPreferences(home))
	}
	return watch, nil
}
