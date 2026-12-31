package installer

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

const (
	ompConfig         = "config" // omp's settings command
	ompSettingTimeout = 20 * time.Second
)

// ompCLI runs omp's own command line on one of its homes.
type ompCLI struct {
	runner deps.Runner
	binary string // "" is omp's own name
}

// settings is every setting the home's own config.yml sets, by key. omp's list
// withholds a credential's value: it is asked for alone when wanted names it.
func (omp ompCLI) settings(
	ctx context.Context, home string, wanted map[string]ompSetting,
) (map[string]json.RawMessage, error) {
	out, err := omp.run(ctx, home, ompConfig, "list", "--scope=global", "--json")
	if err != nil {
		return nil, err
	}
	type entry struct {
		Value    json.RawMessage `json:"value"`
		Redacted bool            `json:"redacted"`
	}
	var listed map[string]entry
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("read omp's settings in %s: %w", home, err)
	}
	values := make(map[string]json.RawMessage, len(listed))
	for key, setting := range listed {
		if _, ask := wanted[key]; ask && setting.Redacted {
			if out, err = omp.run(ctx, home, ompConfig, "get", key, "--json"); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(out, &setting); err != nil {
				return nil, fmt.Errorf("read omp's %s in %s: %w", key, home, err)
			}
		}
		values[key] = setting.Value
	}
	return values, nil
}

// run runs omp on one home. omp writes its own config.yml, under its own lock,
// so a chat changing a setting at the same moment loses nothing.
func (omp ompCLI) run(ctx context.Context, home string, args ...string) ([]byte, error) {
	engine := pfmengine.MustLookup(pfmengine.OMP)
	ctx, cancel := context.WithTimeout(ctx, ompSettingTimeout)
	defer cancel()
	argv := append([]string{cmp.Or(omp.binary, engine.Binary)}, args...)
	command := strings.Join(argv[:min(len(argv), 5)], " ") // without the value, which may be a credential
	result, err := omp.runner.Run(ctx, argv, deps.RunOptions{
		// A profile this shell runs under would answer for its own home instead.
		Env: append(os.Environ(), engine.HomeEnv+"="+home, "OMP_PROFILE="), Dir: home,
	})
	if err != nil {
		return nil, fmt.Errorf("%s in %s: %w: %s", command, home, err, bytes.TrimSpace(result.Stderr))
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("%s in %s: exit %d: %s", command, home, result.ExitCode, bytes.TrimSpace(result.Stderr))
	}
	return result.Stdout, nil
}

// sameOMPValue compares two JSON values, a map's whatever the order of its keys; an absent one equals none.
func sameOMPValue(one, other json.RawMessage) bool {
	var left, right any
	if json.Unmarshal(one, &left) != nil || json.Unmarshal(other, &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}
