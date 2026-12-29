package claudelaunch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const themeSyncOwnsIt = "theme sync owns it"

// themeForLaunch leaves the account settings.json in charge while theme sync
// is enabled, except in a named Herdr session (HERDR_SESSION, the launching
// process's) with a theme of its own: that theme is pinned. A pin is read at
// launch, so a running chat takes a session's new theme when it is resumed.
// A failed state read keeps the configured pin and reports why.
func themeForLaunch(configured string) (value, note string) {
	enabled, sessions, err := readThemeSync()
	if err != nil {
		obs.Logger(context.Background()).Warn(
			"claudelaunch: theme sync state unreadable; keeping configured theme",
			obs.FieldErr, err.Error(),
		)
		return configured, "theme sync state unreadable; carrying pin"
	}
	session := paths.OSEnv{}.Get("HERDR_SESSION")
	if own := sessions[session].Value; enabled && session != "" && own != "" {
		return own, "Herdr session " + session + "'s own theme"
	}
	if enabled {
		return "", themeSyncOwnsIt
	}
	return configured, ""
}

// themeSyncSession is a named Herdr session's own theme in the theme sync
// state (themesync herdr_session.go writes it).
type themeSyncSession struct {
	Value string `json:"value"`
}

// Read only the enabled bit and the sessions' own theme values here: pulling
// the surface synchronizer into the launch registry would couple launches to
// its engine and follower machinery.
// Home is the operator/jail home, not Request.Home (the pfm install home).
func readThemeSync() (bool, map[string]themeSyncSession, error) {
	home, err := paths.Home()
	if err != nil {
		return false, nil, fmt.Errorf("resolve theme sync home: %w", err)
	}
	path := filepath.Join(home, ".local", "state", "pfm", "theme", "state.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("read theme sync state %s: %w", path, err)
	}
	var state struct {
		Enabled       bool                        `json:"enabled"`
		HerdrSessions map[string]themeSyncSession `json:"herdrSessions"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return false, nil, fmt.Errorf("parse theme sync state %s: %w", path, err)
	}
	return state.Enabled, state.HerdrSessions, nil
}
