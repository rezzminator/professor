package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// CallmeterCostLedgerDirEnv is callmeter's own option naming the cost ledger
// it reads; callmeter reads none while it is unset.
const CallmeterCostLedgerDirEnv = "CALLMETER_COST_LEDGER_DIR"

// EffectiveClaudeEnv is claude.env as pfm writes it. While callmeter is among
// claude.plugins it also hands callmeter pfm's cost ledger (paths.CostLedgerDir
// under home) through CallmeterCostLedgerDirEnv, unless claude.env names one.
func (config Config) EffectiveClaudeEnv(env paths.Env, home string) map[string]string {
	result := maps.Clone(config.Claude.Env)
	if result == nil {
		result = map[string]string{}
	}
	callmeter := slices.ContainsFunc(config.Claude.Plugins, func(plugin ClaudePlugin) bool {
		return plugin.Name() == "callmeter"
	})
	if _, named := result[CallmeterCostLedgerDirEnv]; callmeter && !named {
		// An unresolved home would hand callmeter a path relative to its cwd.
		if dir := paths.CostLedgerDir(env, home); filepath.IsAbs(dir) {
			result[CallmeterCostLedgerDirEnv] = dir
		}
	}
	return result
}

// claudeEnvNamePattern is a claude.env name: upper snake, starting with a
// letter, so it is a portable environment variable name.
var claudeEnvNamePattern = lazyregexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// claudeEnvRefused names plugin variables owned by launch or pfm's process.
// claudelaunch imports config, so its registry parity is checked from that
// package by TestClaudeEnvRefusesLaunchNames rather than an import cycle here.
var claudeEnvRefused = map[string]string{
	"CACHE_LIVE_CONTROL_MAIN_TTL":   "is set on every launch from claude.cache1h: set that key instead",
	"CACHE_LIVE_CONTROL_AGENTS_TTL": "is discarded on every launch as inherited state: set CACHE_LIVE_CONTROL_SUBAGENT_TTL instead",
	"CALLMETER_HOME":                "is read by pfm itself, which builds callmeter's binary under it: export it where pfm runs instead",
	"ENGINE_SYNC_HOME":              "is read by pfm itself, which runs engine-sync from it: export it where pfm runs instead",
}

// claudeEnvSet reports whether raw carries claude.env: absent and null are unset.
func claudeEnvSet(raw json.RawMessage) bool {
	return len(raw) != 0 && !jsonNull(raw)
}

func jsonNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// jsonString decodes raw as a JSON string; null is not one.
func jsonString(raw json.RawMessage) (string, bool) {
	var value string
	if jsonNull(raw) || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

// DecodeEnv decodes an environment object under key (claude.env, a settings
// file's envs): names upper snake, values strings, launch-owned plugin names
// refused.
func DecodeEnv(key string, raw json.RawMessage) (map[string]string, error) {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf(
			"%s must be an object of variable names to string values, got %s", key, bytes.TrimSpace(raw),
		)
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	env := make(map[string]string, len(entries))
	for _, name := range names {
		if !claudeEnvNamePattern.MatchString(name) {
			return nil, fmt.Errorf(
				"%s name %q must be upper snake: A-Z, 0-9 and _, starting with a letter", key, name,
			)
		}
		if reason, refused := claudeEnvRefused[name]; refused {
			return nil, fmt.Errorf("%s.%s %s", key, name, reason)
		}
		var value *string
		if err := json.Unmarshal(entries[name], &value); err != nil || value == nil {
			return nil, fmt.Errorf("%s.%s must be a string, got %s", key, name, entries[name])
		}
		env[name] = *value
	}
	return env, nil
}
