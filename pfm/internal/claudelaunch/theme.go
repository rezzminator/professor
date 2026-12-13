package claudelaunch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const themeSyncOwnsIt = "theme sync owns it"

// RefreshThemePin reapplies sync ownership to a saved Render recipe: the
// theme pin is dropped, or set to the Herdr session's own theme. Render
// appends its own --settings last; preceding caller settings stay untouched.
// A settings filename is caller-owned and is never edited.
func RefreshThemePin(args []string) ([]string, error) {
	theme, note := themeForLaunch("")
	if note != themeSyncOwnsIt && theme == "" {
		return args, nil
	}
	for index := len(args) - 1; index >= 0; index-- {
		flag, payload, inline := splitValueFlag(args[index])
		if flag != flagSettings {
			continue
		}
		if !inline {
			if index+1 >= len(args) {
				return nil, fmt.Errorf("refresh theme pin: %s requires a value", flagSettings)
			}
			payload = args[index+1]
		}
		if !strings.HasPrefix(strings.TrimSpace(payload), "{") {
			return args, nil
		}
		var settings map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &settings); err != nil {
			return nil, fmt.Errorf("refresh theme pin: parse settings: %w", err)
		}
		current, pinned := settings[knobTheme]
		switch want, _ := json.Marshal(theme); {
		case theme == "" && !pinned, theme != "" && bytes.Equal(current, want):
			return args, nil
		case theme == "":
			delete(settings, knobTheme)
		default:
			settings[knobTheme] = want
		}
		encoded, err := json.Marshal(settings)
		if err != nil {
			return nil, fmt.Errorf("refresh theme pin: encode settings: %w", err)
		}
		refreshed := append([]string(nil), args...)
		if inline {
			refreshed[index] = flagSettings + "=" + string(encoded)
		} else {
			refreshed[index+1] = string(encoded)
		}
		return refreshed, nil
	}
	return args, nil
}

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
