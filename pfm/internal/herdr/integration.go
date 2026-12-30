package herdr

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Herdr's own bundled Claude integration: `herdr integration install claude`
// writes ClaudeIntegrationScript into {CLAUDE_CONFIG_DIR}/hooks and adds one
// SessionStart hook running it to {CLAUDE_CONFIG_DIR}/settings.json, through a
// symlinked settings.json. Config dirs sharing one settings.json each add their
// own entry, so the hook would fire once per dir: the store, never the dir, is
// the unit that holds exactly one.
const (
	// Binary is the herdr executable's name on PATH.
	Binary                  = "herdr"
	ClaudeIntegrationScript = "herdr-agent-state.sh"
	ClaudeConfigDirEnv      = "CLAUDE_CONFIG_DIR"
	claudeSettingsName      = "settings.json"
)

// HostBinary is the herdr a host runs: HERDR_BIN_PATH when set, else Binary.
func HostBinary(getenv func(string) string) string {
	if binary := getenv(EnvBin); binary != "" {
		return binary
	}
	return Binary
}

// ClaudeIntegrationArgv is the install of Herdr's Claude integration, run
// through binary with ClaudeConfigDirEnv naming the config dir it installs into.
func ClaudeIntegrationArgv(binary string) []string {
	return []string{binary, "integration", "install", Label(pfmengine.Claude)}
}

// ClaudeIntegrationCommand is that install for dir through binary (HostBinary)
// as one shell line: the command doctor's fix and the installer's rows print. A
// binary other than Binary is a path from EnvBin, quoted.
func ClaudeIntegrationCommand(binary, dir string) string {
	if binary != Binary {
		binary = cmdparse.Quote(binary)
	}
	return ClaudeConfigDirEnv + "=" + cmdparse.Quote(dir) + " " + strings.Join(ClaudeIntegrationArgv(binary), " ")
}

// ClaudeStore is one physical Claude settings.json and the config dirs sharing it.
type ClaudeStore struct {
	// Settings is the physical settings.json path (symlinks resolved).
	Settings string
	// Dirs are the config dirs whose settings.json is Settings, in roster order.
	Dirs []string
	// Hooks are the hook commands in Settings naming ClaudeIntegrationScript,
	// events in name order, each event's in file order.
	Hooks []string
	// Chosen is the config dir the integration installs under: the dir whose
	// hooks/ClaudeIntegrationScript the single existing hook names, else Dirs[0].
	Chosen string
	// Err is a settings.json that could not be read or decoded: Hooks is then
	// unknown, never empty.
	Err error
}

// ClaudeStores groups Claude config dirs, in roster order, by the physical
// settings.json they share and scans each store once.
func ClaudeStores(dirs []string) []ClaudeStore {
	var stores []ClaudeStore
	index := map[string]int{}
	for _, dir := range dirs {
		settings := paths.PhysicalPath(filepath.Join(dir, claudeSettingsName))
		at, seen := index[settings]
		if !seen {
			index[settings] = len(stores)
			stores = append(stores, ClaudeStore{Settings: settings, Dirs: []string{dir}})
			continue
		}
		if !slices.Contains(stores[at].Dirs, dir) {
			stores[at].Dirs = append(stores[at].Dirs, dir)
		}
	}
	for at := range stores {
		store := &stores[at]
		store.Chosen = store.Dirs[0]
		store.Hooks, store.Err = ClaudeIntegrationHooks(store.Settings)
		if len(store.Hooks) == 1 {
			if dir := claudeIntegrationDir(store.Hooks[0]); dir != "" {
				store.Chosen = dir
			}
		}
	}
	return stores
}

// ClaudeIntegrationHooks lists the hook commands of any event in the Claude
// settings.json at path that name ClaudeIntegrationScript. A missing file holds
// none; one that cannot be read or decoded is an error, never none found.
func ClaudeIntegrationHooks(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Claude settings %s: %w", path, err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("decode Claude settings %s: %w", path, err)
	}
	var commands []string
	for _, event := range slices.Sorted(maps.Keys(settings.Hooks)) {
		for _, entry := range settings.Hooks[event] {
			for _, hook := range entry.Hooks {
				if strings.Contains(hook.Command, ClaudeIntegrationScript) {
					commands = append(commands, hook.Command)
				}
			}
		}
	}
	return commands, nil
}

// claudeIntegrationDir is the config dir whose hooks/ClaudeIntegrationScript
// command runs (Herdr writes `bash '{dir}/hooks/herdr-agent-state.sh' session`),
// or "" when no word of it is that script. A guarded command is read past its guard.
func claudeIntegrationDir(command string) string {
	words, err := cmdparse.SplitShellWords(command)
	if err != nil {
		return ""
	}
	for _, word := range words {
		if filepath.Base(word) == ClaudeIntegrationScript && filepath.Base(filepath.Dir(word)) == "hooks" {
			return filepath.Dir(filepath.Dir(word))
		}
	}
	return ""
}

// Herdr's own bundled omp integration: `herdr integration install omp` writes one extension into the omp agent
// directory's extensions/, which reports the pane's state and session under OMPSource. Herdr finds that directory
// by ompConfigDirEnv, else ~/.omp; it refuses to install under omp's own variable, which its Pi integration
// reads too (Herdr 0.9.5).
const (
	ompConfigDirEnv = "PI_CONFIG_DIR"
	// IntegrationMissing, IntegrationOutdated and IntegrationCurrent open the state `herdr integration status`
	// prints for an integration.
	IntegrationMissing  = "not installed"
	IntegrationOutdated = "outdated"
	IntegrationCurrent  = "current"
)

// OMPSource is the source Herdr's omp integration reports a pane's state and session under.
func OMPSource() string { return "herdr:" + Label(pfmengine.OMP) }

// OMPIntegrationEnv is environ with Herdr's integration commands aimed at agent, an omp agent directory
// ({config dir}/agent, as every omp account's home is).
func OMPIntegrationEnv(environ []string, agent string) []string {
	kept := without(environ, []string{pfmengine.MustLookup(pfmengine.OMP).HomeEnv, ompConfigDirEnv})
	return append(kept, ompConfigDirEnv+"="+filepath.Dir(agent))
}

// OMPIntegrationArgv is the install of Herdr's omp integration through binary, an outdated one's update too.
func OMPIntegrationArgv(binary string) []string {
	return []string{binary, "integration", "install", Label(pfmengine.OMP)}
}

// OMPIntegrationCommand is ClaudeIntegrationCommand's omp twin: the install for agent as one shell line.
func OMPIntegrationCommand(binary, agent string) string {
	if binary != Binary {
		binary = cmdparse.Quote(binary)
	}
	return "env -u " + pfmengine.MustLookup(pfmengine.OMP).HomeEnv + " " + ompConfigDirEnv + "=" +
		cmdparse.Quote(filepath.Dir(agent)) + " " + strings.Join(OMPIntegrationArgv(binary), " ")
}

// IntegrationStates maps each engine word of a `{engine}: {state}` line of
// `herdr integration status` to its state text. Lines without a colon are skipped; an installed
// state wins over a "not installed" line of the same engine, whatever the order.
func IntegrationStates(output []byte) map[string]string {
	states := map[string]string{}
	for line := range strings.SplitSeq(string(output), "\n") {
		engine, state, found := strings.Cut(line, ":")
		engine, state = strings.TrimSpace(engine), strings.TrimSpace(state)
		if !found || engine == "" || state == "" {
			continue
		}
		if previous, seen := states[engine]; !seen || strings.HasPrefix(previous, IntegrationMissing) {
			states[engine] = state
		}
	}
	return states
}
