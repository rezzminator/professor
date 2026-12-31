package config

import (
	"encoding/json"
	"fmt"
)

// KeyOMPSettings names omp.settings, an object of omp setting key to value,
// which pfm install writes over pfm's shipped omp settings into every omp home.
// Machine-wide, as herdr.settings is.
const KeyOMPSettings = "omp.settings"

// applyOMPSettings decodes the file's omp.settings; absent and null leave it unset.
func applyOMPSettings(result *Config, raw json.RawMessage) error {
	if !claudeEnvSet(raw) {
		return nil
	}
	settings, err := decodeSettingsObject(raw, KeyOMPSettings, "omp setting keys")
	if err != nil {
		return fmt.Errorf("config %s: %w", result.Path, err)
	}
	result.OMP.Settings = settings
	result.Sources[KeyOMPSettings] = SourceFile
	return nil
}

// OMPSettingsSummary is the `pfm config show` line of omp.settings: its value and source.
func (config Config) OMPSettingsSummary() string {
	if config.OMP.Settings == nil {
		return config.jsonSummary(KeyOMPSettings, nil)
	}
	return config.jsonSummary(KeyOMPSettings, config.OMP.Settings)
}
