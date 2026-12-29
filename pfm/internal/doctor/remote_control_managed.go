package doctor

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
)

// Managed policy outranks account settings. Matching values across managed
// sources are unambiguous; conflicting values are reported as unknown rather
// than guessing an undocumented ordering between the monolith and drop-ins.
type remoteControlManagedPolicy struct {
	value         *bool
	sources       []string
	conflict      bool
	env           map[string]string
	helper        *string
	layerConflict bool
}

func readManagedRemoteControlPolicy(dir string) (remoteControlManagedPolicy, error) {
	var policy remoteControlManagedPolicy
	if !filepath.IsAbs(dir) {
		return policy, fmt.Errorf("managed policy %q: expected absolute settings directory", dir)
	}
	candidates := []string{filepath.Join(filepath.Dir(dir), "managed-settings.json")}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		// A dangling directory symlink is unreadable policy, not its absence.
		if _, statErr := os.Lstat(dir); statErr == nil {
			return policy, fmt.Errorf("managed policy enumerate %s: %w", dir, err)
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return policy, fmt.Errorf("managed policy inspect %s: %w", dir, statErr)
		}
	} else if err != nil {
		return policy, fmt.Errorf("managed policy enumerate %s: %w", dir, err)
	}
	// Match the visible regular-file/symlink enumeration Claude uses, also
	// followed by installer.inspectPrependPlugins. Never follow hidden entries.
	for _, entry := range entries {
		name := entry.Name()
		listed := entry.Type().IsRegular() || entry.Type()&fs.ModeSymlink != 0
		if listed && !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".json") {
			candidates = append(candidates, filepath.Join(dir, name))
		}
	}
	for _, path := range candidates {
		settings, err := readRemoteControlSettings(path)
		if err != nil {
			return policy, fmt.Errorf("managed policy %w", err)
		}
		if settings == nil {
			continue
		}
		if policy.env == nil {
			policy.env = make(map[string]string)
		}
		for _, name := range remoteControlEnvNames {
			if value, set := settings.Env[name]; set {
				if previous, exists := policy.env[name]; exists && previous != value {
					policy.layerConflict = true
				}
				policy.env[name] = value
			}
		}
		if settings.APIKeyHelper != nil {
			if policy.helper != nil && *policy.helper != *settings.APIKeyHelper {
				policy.layerConflict = true
			}
			policy.helper = settings.APIKeyHelper
		}
		if settings.DisableRemoteControl == nil {
			continue
		}
		if policy.value != nil && *policy.value != *settings.DisableRemoteControl {
			policy.conflict = true
		}
		policy.value = settings.DisableRemoteControl
		policy.sources = append(policy.sources, path)
	}
	return policy, nil
}

func (policy remoteControlManagedPolicy) blockers() []string {
	source := strings.Join(policy.sources, ", ")
	if policy.layerConflict {
		return []string{"managed settings have conflicting Remote Control environment or helper values; " +
			"precedence not verified"}
	}
	if policy.conflict {
		return []string{"managed settings disableRemoteControl has conflicting values in " + source +
			"; effective managed policy precedence not verified"}
	}
	if policy.value != nil && *policy.value {
		return []string{"managed settings " + source + " disableRemoteControl=true"}
	}
	return nil
}

type remoteControlSettings struct {
	Env                  map[string]string `json:"env"`
	DisableRemoteControl *bool             `json:"disableRemoteControl"`
	APIKeyHelper         *string           `json:"apiKeyHelper"`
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
