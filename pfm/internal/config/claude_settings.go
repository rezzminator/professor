package config

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/rezzminator/professor/pfm/internal/obs"
)

// KeyClaudeSkillOverrides is the settings key listing how Claude Code shows each skill, merged per skill.
const KeyClaudeSkillOverrides = "skillOverrides"

// LayerClaudeSettings is layers laid over one another in order (MergeClaudeSettings), into a copy: the
// machine's claude.settings, then an account's or a project's. Nil when no layer sets a key.
func LayerClaudeSettings(layers ...map[string]any) (map[string]any, error) {
	var result map[string]any
	for _, layer := range layers {
		clone, err := cloneClaudeSettings(layer)
		if err != nil {
			return nil, err
		}
		if clone == nil {
			continue
		}
		if result == nil {
			result = clone
			continue
		}
		MergeClaudeSettings(result, clone)
	}
	return result, nil
}

// MergeClaudeSettings lays owner over settings in place: owner's keys win whole, except env and
// skillOverrides, merged variable by variable and skill by skill (the later value winning), and hooks, where
// each event runs settings' hooks, then owner's.
func MergeClaudeSettings(settings, owner map[string]any) {
	for key, value := range owner {
		mine, ours := value.(map[string]any)
		theirs, held := settings[key].(map[string]any)
		switch {
		case key == keyClaudeHooks && ours && held:
			for event, entries := range mine {
				pfmEntries, _ := theirs[event].([]any)
				ownerEntries, _ := entries.([]any)
				theirs[event] = append(append([]any(nil), pfmEntries...), ownerEntries...)
			}
		case (key == keyClaudeEnv || key == KeyClaudeSkillOverrides) && ours && held:
			mergeClaudeEntries(theirs, mine)
		case key == keyClaudeEnv && ours:
			if pfmEnv, typed := settings[key].(map[string]string); typed {
				merged := make(map[string]any, len(pfmEnv)+len(mine))
				for name, variable := range pfmEnv {
					merged[name] = variable
				}
				mergeClaudeEntries(merged, mine)
				settings[key] = merged
				continue
			}
			settings[key] = value
		default:
			settings[key] = value
		}
	}
}

// mergeClaudeEntries lays layer's env variables or skills over entries, a null included: it outranks an
// earlier layer's value until DropNullClaudeSettings removes it on the wire, the one way a layer turns off
// what an earlier one set (Claude Code reads any value of a flag variable as on).
func mergeClaudeEntries(entries, layer map[string]any) {
	maps.Copy(entries, layer)
}

// DropNullClaudeSettings removes the top-level keys, the env variables and the skillOverrides entries
// settings sets to null, once every layer is merged: a null turns off what an earlier layer or the shipped
// defaults set, so the launch carries no value of its own there and Claude reads the account's settings.json.
func DropNullClaudeSettings(settings map[string]any) {
	maps.DeleteFunc(settings, func(_ string, value any) bool { return value == nil })
	for _, key := range []string{keyClaudeEnv, KeyClaudeSkillOverrides} {
		if entries, ok := settings[key].(map[string]any); ok {
			maps.DeleteFunc(entries, func(_ string, value any) bool { return value == nil })
		}
	}
}

// checkClaudeSkillOverrides refuses a skillOverrides that is neither null nor an object of strings and nulls.
func checkClaudeSkillOverrides(settings map[string]any, source string) error {
	value := settings[KeyClaudeSkillOverrides]
	if value == nil {
		return nil
	}
	skills, object := value.(map[string]any)
	if !object {
		return fmt.Errorf("%s: %q is not a JSON object", source, KeyClaudeSkillOverrides)
	}
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		if _, text := skills[name].(string); !text && skills[name] != nil {
			return fmt.Errorf("%s: %s.%s is not a string or null", source, KeyClaudeSkillOverrides, name)
		}
	}
	return nil
}

// cloneClaudeSettings is a deep copy of settings, so a launch merging into it never writes into the
// layer it came from.
func cloneClaudeSettings(settings map[string]any) (map[string]any, error) {
	if len(settings) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(settings)
	if err != nil {
		return nil, fmt.Errorf("copy claude.settings: %w", err)
	}
	var clone map[string]any
	if err := json.Unmarshal(encoded, &clone); err != nil {
		return nil, fmt.Errorf("copy claude.settings: %w", err)
	}
	return clone, nil
}

// AccountClaudeSettings is account id's own accounts[].claude.settings overlay, nil when it sets none.
func (config Config) AccountClaudeSettings(id int) map[string]any {
	if account, ok := config.AccountByID(id); ok && account.Claude != nil && len(account.Claude.Settings) != 0 {
		return account.Claude.Settings
	}
	return nil
}

// ForeignAccountEnv is every env name an overlay of an account other than id sets, sorted (id 0: every
// overlay's). A launch drops these from the environment it inherits: they are another account's.
func (config Config) ForeignAccountEnv(id int) []string {
	names := map[string]bool{}
	for _, account := range config.Accounts {
		if account.ID == id {
			continue
		}
		env, _ := config.AccountClaudeSettings(account.ID)[keyClaudeEnv].(map[string]any)
		for name := range env {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

// QuerySeat is the roster a query of the account at configDir launches with, and that account's id: the
// accounts' ids, dirs and overlays with binary, nothing else of the machine's. A dir of no account is a
// one-account roster of its own.
func (config Config) QuerySeat(configDir, binary string) (Config, int) {
	seat := Config{Claude: ClaudePrefs{Binary: binary}}
	id := config.AccountOwningConfigDir(configDir)
	if id == 0 {
		seat.Accounts = []Account{{ID: 1, ConfigDir: configDir}}
		return seat, 1
	}
	for _, account := range config.Accounts {
		row := Account{ID: account.ID, ConfigDir: account.ConfigDir}
		if overlay := config.AccountClaudeSettings(account.ID); overlay != nil {
			row.Claude = &ClaudePrefs{Settings: overlay}
		}
		seat.Accounts = append(seat.Accounts, row)
	}
	return seat, id
}

// layerAccountClaudeSettings is machine laid under account id's overlay (EffectiveClaude); machine itself when
// the account sets none, so such a launch is byte-identical to the machine's.
func (config Config) layerAccountClaudeSettings(id int, machine map[string]any) map[string]any {
	overlay := config.AccountClaudeSettings(id)
	if overlay == nil {
		return machine
	}
	layered, err := LayerClaudeSettings(machine, overlay)
	if err != nil {
		// Load decoded both layers from JSON, so the copy cannot fail on them; the machine's stand.
		obs.Logger(context.Background()).Error("config: layer account claude.settings",
			"account", id, obs.FieldErr, err.Error())
		return machine
	}
	return layered
}
