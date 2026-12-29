package doctor

// The Claude settings files the remote_control rows read: an account's settings.json, with claude.settings laid over
// it, and each managed policy file.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
)

type remoteControlSettings struct {
	Env                  settingsEnv `json:"env"`
	DisableRemoteControl *bool       `json:"disableRemoteControl"`
	APIKeyHelper         *string     `json:"apiKeyHelper"`
}

// settingsEnv is the env block of a Claude settings file, each value as scalarEnvText reads it, a null left out. An
// object or list value is an error.
type settingsEnv map[string]string

func (env *settingsEnv) UnmarshalJSON(raw []byte) error {
	var values map[string]any
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	if values == nil {
		*env = nil
		return nil
	}
	read := make(settingsEnv, len(values))
	for name, value := range values {
		text, set, err := scalarEnvText(value)
		if err != nil {
			return err
		}
		if set {
			read[name] = text
		}
	}
	*env = read
	return nil
}

// scalarEnvText is one decoded settings.json env value as claudelaunch.EnvText renders it; false for a null. A number
// is the float64 Claude Code, a JavaScript program, reads: 1.50 is "1.5". An object or list is an error naming no
// value.
func scalarEnvText(value any) (string, bool, error) {
	switch value.(type) {
	case map[string]any, []any:
		return "", false, errors.New("env value is an object or a list")
	}
	text, set := claudelaunch.EnvText(value)
	return text, set, nil
}

// readEffectiveRemoteControlSettings is the account's settings.json with the effective claude.settings (machine, then
// account overlay) laid over it by config.LayerClaudeSettings, its nulls dropped, as the launch does. A missing file is nil
// when the overlay sets nothing. An env value of claude.settings is read as claudelaunch.EnvText renders it for the
// launch. An error names the key of a wrong type, never a value.
func readEffectiveRemoteControlSettings(path string, overlay map[string]any) (*remoteControlSettings, error) {
	raw, err := readSettingsFile(path)
	if err != nil {
		return nil, err
	}
	var settings *remoteControlSettings
	if raw != nil {
		if settings, err = parseRemoteControlSettings(path, raw); err != nil {
			return nil, err
		}
	}
	if len(overlay) == 0 {
		return settings, nil
	}
	invalid := fmt.Errorf("parse settings %s with claude.settings: invalid settings object", path)
	var file map[string]any
	if raw != nil && json.Unmarshal(raw, &file) != nil {
		return nil, invalid
	}
	// A null in claude.settings leaves the launch's --settings without that key, so settings.json's stands.
	launched, err := config.LayerClaudeSettings(overlay)
	if err != nil {
		return nil, invalid
	}
	config.DropNullClaudeSettings(launched)
	layered, err := config.LayerClaudeSettings(file, launched)
	if err != nil {
		return nil, invalid
	}
	env, _ := layered["env"].(map[string]any)
	for name, value := range env {
		if text, set := claudelaunch.EnvText(value); set {
			env[name] = text
		}
	}
	merged, err := json.Marshal(layered)
	if err != nil {
		return nil, invalid
	}
	settings = nil
	if err := json.Unmarshal(merged, &settings); err != nil {
		var wrong *json.UnmarshalTypeError
		if errors.As(err, &wrong) {
			return nil, fmt.Errorf("parse settings %s with claude.settings: %s has the wrong type", path, wrong.Field)
		}
		return nil, invalid
	}
	return settings, nil
}

func readRemoteControlSettings(path string) (*remoteControlSettings, error) {
	raw, err := readSettingsFile(path)
	if err != nil || raw == nil {
		return nil, err
	}
	return parseRemoteControlSettings(path, raw)
}

// readSettingsFile is the bytes of path, nil when nothing is there.
func readSettingsFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// A dangling shared-store symlink is broken state, not an account
		// that was never set up. Lstat distinguishes it from an absent file.
		if _, statErr := os.Lstat(path); errors.Is(statErr, fs.ErrNotExist) {
			return nil, nil
		} else if statErr != nil {
			return nil, fmt.Errorf("inspect settings %s: %w", path, statErr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read settings %s: %w", path, err)
	}
	return raw, nil
}

func parseRemoteControlSettings(path string, raw []byte) (*remoteControlSettings, error) {
	var settings *remoteControlSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		// JSON type errors can contain input values; never expose credentials.
		return nil, fmt.Errorf("parse settings %s: invalid settings object", path)
	}
	if settings == nil {
		return nil, fmt.Errorf("parse settings %s: expected settings object", path)
	}
	return settings, nil
}
