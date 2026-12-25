package claudelaunch

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

type Resolved struct {
	Knob  Knob
	Value string
	Won   string
}

// Resolve reports the value and winning source of every registry row.
func Resolve(machine pfmconfig.Config, account int) []Resolved {
	prefs := machine.Claude
	accountIndex := -1
	overrides, overridesErr := accountOverrideKeys(machine.Path, account)
	if account != 0 {
		prefs = machine.EffectiveClaude(account)
		for index, candidate := range machine.Accounts {
			if candidate.ID == account {
				accountIndex = index
				break
			}
		}
	}
	rows := make([]Resolved, 0, len(Knobs()))
	for _, knob := range Knobs() {
		row := Resolved{Knob: knob, Won: defaultWord, Value: unsetWord}
		switch knob.Source {
		case SourceConstant:
			row.Won = "constant"
			if knob.Wire == WireUnset {
				row.Value = unsetWord
			} else {
				row.Value = settingText(knob.Default)
			}
			if value, set := layeredDefault(knob, prefs.Settings); set {
				row.Value, row.Won = settingText(value), configWord
			}
		case SourceAccount:
			if accountIndex >= 0 {
				selected := machine.Accounts[accountIndex]
				if knob.Name == knobNoFlicker {
					row.Value, row.Won = noFlickerValue(selected.ConfigDir, prefs.Settings), accountWord
				} else {
					row.Value = selected.ConfigDir
					row.Won = accountWord
				}
			}
		case SourceConfig, SourceLaunchThenConfig:
			row.Value = configValue(knob.Name, prefs, machine)
			key := "claude." + knob.Name
			// Unread override keys fall back to a value differing from the machine's, and say so.
			if accountIndex >= 0 &&
				(overrides[knob.Name] || machine.Source(fmt.Sprintf("accounts[%d].claude.%s", accountIndex, knob.Name)) == pfmconfig.SourceFile ||
					(overridesErr != nil && row.Value != configValue(knob.Name, machine.Claude, machine))) {
				row.Won = accountWord
			} else if machine.Source(
				key,
			) == pfmconfig.SourceFile {
				row.Won = configWord
			}
			if accountIndex >= 0 && overridesErr != nil {
				row.Won += " (" + overridesErr.Error() + ")"
			}
		case SourceHost:
			row.Value, row.Won = shellValue()
		case SourceMachineConfig:
			row.Value = configValue(knob.Name, prefs, machine)
			if machine.MCPServerSource(pfmconfig.MCPServerChat) != pfmconfig.SourceDefault {
				row.Won = configWord
			}
		}
		if knob.Name == knobTheme {
			theme, note := themeForLaunch(prefs.Theme)
			if theme == "" {
				row.Value = unsetWord
			} else {
				row.Value = theme
			}
			if note == themeSyncOwnsIt {
				row.Won = note
			} else if note != "" {
				row.Won += " (" + note + ")"
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// The config decoder records sources for most account fields, but not the
// simple string fields. Presence is needed when an override equals its parent.
// An account with no claude block overrides nothing; a document that cannot be
// read is an error, never an empty override set.
func accountOverrideKeys(path string, account int) (map[string]bool, error) {
	if path == "" || account == 0 {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("account overrides unread: %w", err)
	}
	var document struct {
		Accounts []map[string]json.RawMessage `json:"accounts"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, fmt.Errorf("account overrides unread: decode %s: %w", path, err)
	}
	for _, entry := range document.Accounts {
		var id int
		if err := json.Unmarshal(entry["id"], &id); err != nil || id != account {
			continue
		}
		block, found := entry[pfmengine.MustLookup(pfmengine.Claude).LongName]
		if !found {
			return nil, nil
		}
		var overrides map[string]json.RawMessage
		if err := json.Unmarshal(block, &overrides); err != nil {
			return nil, fmt.Errorf("account overrides unread: decode account %d of %s: %w", account, path, err)
		}
		keys := make(map[string]bool, len(overrides))
		for key := range overrides {
			keys[key] = true
		}
		return keys, nil
	}
	return nil, nil
}

func configValue(name string, prefs pfmconfig.ClaudePrefs, machine pfmconfig.Config) string {
	switch name {
	case knobBinary:
		return prefs.Binary
	case knobCache1H:
		return strconv.FormatBool(prefs.Cache1H)
	case knobSystemPrompt:
		if prefs.SystemPrompt == "" {
			return productionMode
		}
		return prefs.SystemPrompt
	case knobRemoteControl:
		return strconv.FormatBool(prefs.RemoteControl)
	case knobCostLedger:
		return strconv.FormatBool(prefs.CostLedger)
	case knobStatusLine:
		if prefs.StatusLine == "" {
			return statusLineDefault
		}
		return prefs.StatusLine
	case knobTheme:
		if prefs.Theme == "" {
			return unsetWord
		}
		return prefs.Theme
	case knobPermissionMode:
		return prefs.PermissionMode
	case knobMCP:
		var enabled []string
		for _, name := range []string{pfmconfig.MCPServerChat} {
			if machine.MCPServers[name].Enabled {
				enabled = append(enabled, name)
			}
		}
		if len(enabled) == 0 {
			return unsetWord
		}
		return strings.Join(enabled, ",")
	}
	return unsetWord
}
