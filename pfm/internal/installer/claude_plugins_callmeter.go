package installer

import (
	"errors"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// callmeterPlugin is the plugin whose hooks run a Go binary: its wrapper runs
// {callmeter home}/bin/{plugin.json version}/callmeter and downloads a release
// binary only when that file is missing. A checkout copy therefore needs the binary
// built from the same checkout in place before the copy is refreshed.
const callmeterPlugin = "callmeter"

// callmeterBinaryPath is where the callmeter wrapper runs version from:
// bin/{version}/callmeter under callmeterHome.
func callmeterBinaryPath(env paths.Env, home, version string) (string, error) {
	root, err := callmeterHome(env, home)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "bin", version, "callmeter"), nil
}

// callmeterLock is the callmeter wrapper's download lock: bin/.lock-{version}.
func callmeterLock(binary string) string {
	version := filepath.Dir(binary)
	return filepath.Join(filepath.Dir(version), ".lock-"+filepath.Base(version))
}

// callmeterHome is the callmeter plugin's home, as callmeter resolves it:
// CALLMETER_HOME, else XDG_STATE_HOME when absolute or home's .local/state,
// plus callmeter.
func callmeterHome(env paths.Env, home string) (string, error) {
	if root := env.Get("CALLMETER_HOME"); root != "" {
		return root, nil
	}
	state := env.Get("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		if home == "" {
			return "", errors.New(
				"callmeter home unresolved: CALLMETER_HOME, XDG_STATE_HOME and the home dir are unset",
			)
		}
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, callmeterPlugin), nil
}

// ClaudePluginEnvironment layers the environment Claude gives plugin hooks over
// pfm's process environment, so install and doctor resolve the same state paths.
func ClaudePluginEnvironment(env paths.Env, overrides map[string]string) paths.Env {
	return claudePluginEnvironment{Env: env, overrides: overrides}
}

type claudePluginEnvironment struct {
	paths.Env
	overrides map[string]string
}

func (env claudePluginEnvironment) Lookup(key string) (string, bool) {
	if value, ok := env.overrides[key]; ok {
		return value, true
	}
	return env.Env.Lookup(key)
}

func (env claudePluginEnvironment) Get(key string) string {
	value, _ := env.Lookup(key)
	return value
}
