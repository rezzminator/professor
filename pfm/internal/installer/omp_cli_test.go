package installer

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// ompSettingsRunner is omp's `config list|get|set|reset` over one home's
// in-memory config. fail is the verb or the key it refuses, hidden the key its
// list withholds, lists how often it listed.
type ompSettingsRunner struct {
	deps.Runner
	home, fail, hidden string
	values             map[string]any
	lists              int
}

func (runner *ompSettingsRunner) Run(
	_ context.Context,
	argv []string,
	options deps.RunOptions,
) (deps.RunResult, error) {
	if !slices.Contains(options.Env, "PI_CODING_AGENT_DIR="+runner.home) {
		return deps.RunResult{}, errors.New("omp ran on another home")
	}
	verb, key := argv[2], argv[3]
	if verb == "set" { // argv is omp config set -- KEY VALUE
		key = argv[4]
	}
	if verb == runner.fail || key == runner.fail {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("config is locked\n")}, nil
	}
	switch verb {
	case "list":
		runner.lists++
		listed := map[string]map[string]any{}
		for key, value := range runner.values {
			listed[key] = map[string]any{"value": value, "type": "any"}
			if key == runner.hidden {
				listed[key] = map[string]any{"redacted": true, "type": "any"}
			}
		}
		out, err := json.Marshal(listed)
		return deps.RunResult{Stdout: out}, err
	case "get":
		out, err := json.Marshal(map[string]any{"key": key, "value": runner.values[key]})
		return deps.RunResult{Stdout: out}, err
	case "set":
		var value any
		if err := json.Unmarshal([]byte(argv[5]), &value); err != nil {
			return deps.RunResult{}, err
		}
		runner.values[key] = value
	case "reset":
		delete(runner.values, key)
	}
	return deps.RunResult{}, nil
}

// TestOMPCLISettings: a credential omp withholds is asked for when wanted and
// stays unknown otherwise; a list omp refuses is its own words, never no settings.
func TestOMPCLISettings(t *testing.T) {
	t.Parallel()
	runner := &ompSettingsRunner{home: t.TempDir(), hidden: "some.token", values: map[string]any{"some.token": "abc"}}
	omp := ompCLI{runner: runner}
	for _, tc := range []struct {
		wanted map[string]ompSetting
		want   string
	}{{nil, ""}, {map[string]ompSetting{"some.token": {}}, `"abc"`}} {
		held, err := omp.settings(t.Context(), runner.home, tc.wanted)
		if got := string(held["some.token"]); err != nil || got != tc.want {
			t.Errorf("wanting %v: some.token = %s, %v; want %s", tc.wanted, got, err, tc.want)
		}
	}
	runner.fail = "list"
	want := "omp config list --scope=global --json in " + runner.home + ": exit 1: config is locked"
	if held, err := omp.settings(t.Context(), runner.home, nil); err == nil || err.Error() != want {
		t.Errorf("a refused list gave %v, %v; want %s", held, err, want)
	}
}
