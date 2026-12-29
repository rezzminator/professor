package claudelaunch

import (
	"encoding/json"
	"errors"
	"fmt"
)

// EnvText is a settings env value as Claude Code, a JavaScript program, reads it: a string kept, a number as the
// float64 it holds (1.50 is "1.5", -0 is "0"; one beyond float64 keeps its own text), else its JSON text; false for a
// null.
func EnvText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case nil:
		return "", false
	case json.Number:
		if number, err := typed.Float64(); err == nil {
			value = number
		} // else beyond float64: its own text is kept
	}
	if value == float64(0) {
		return "0", true // encoding/json writes negative zero as -0
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", false // a value json.Unmarshal produced always marshals
	}
	return string(encoded), true
}

// ScalarEnvText is EnvText for one decoded settings.json env value: false for a null, and an object or list is an
// error naming no value.
func ScalarEnvText(value any) (string, bool, error) {
	switch value.(type) {
	case map[string]any, []any:
		return "", false, errors.New("env value is an object or a list")
	}
	text, set := EnvText(value)
	return text, set, nil
}

// readSettingsEnv reads the env block of a --settings object into SettingsEnv, naming in Warnings what it leaves out,
// a null apart: it sets no variable and is not warned about.
func (parsed *Parsed) readSettingsEnv(settings map[string]any) {
	raw, ok := settings[settingsEnvKey]
	if !ok {
		return
	}
	values, ok := raw.(map[string]any)
	if !ok {
		parsed.Warnings = append(parsed.Warnings, "--settings env: expected object; its variables left out")
		return
	}
	parsed.SettingsEnv = make(map[string]string, len(values))
	for name, value := range values {
		text, set, err := ScalarEnvText(value)
		if err != nil {
			parsed.Warnings = append(parsed.Warnings,
				fmt.Sprintf("--settings env.%s: expected string, number or boolean; left out", name))
			continue
		}
		if set {
			parsed.SettingsEnv[name] = text
		}
	}
}
