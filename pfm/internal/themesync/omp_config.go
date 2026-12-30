package themesync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engine"
)

// ompSlots are omp's two theme settings: it draws the one its terminal's
// background picks.
var ompSlots = []string{"theme.dark", "theme.light"}

// ompConfigTimeout bounds one `omp config` run.
const ompConfigTimeout = time.Minute

// ompSettings is the part of omp's config.yml pfm reads.
type ompSettings struct {
	Theme yaml.Node `yaml:"theme"`
}

// ompThemeSetting is its theme mapping, a slot nil when unset or null.
type ompThemeSetting struct {
	Dark  *string `yaml:"dark"`
	Light *string `yaml:"light"`
}

// ompSlotValues reads the theme slots config.yml (or the config.yaml omp also
// takes) sets, and the path read. An unset or null slot is absent.
func ompSlotValues(home string) (map[string]string, string, error) {
	path := filepath.Join(home, "config.yml")
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		other := filepath.Join(home, "config.yaml")
		if content, err = os.ReadFile(other); errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, path, nil
		}
		path = other
	}
	if err != nil {
		return nil, path, fmt.Errorf("themesync: read %s: %w", path, err)
	}
	var settings ompSettings
	if err := yaml.Unmarshal(content, &settings); err != nil {
		return nil, path, fmt.Errorf("themesync: parse %s: %w", path, err)
	}
	if settings.Theme.Kind == yaml.ScalarNode && settings.Theme.Tag != "!!null" {
		return nil, path, fmt.Errorf("themesync: %s holds omp's old one-line `theme: %s`: "+
			"pick a dark and a light theme in omp's settings once", path, settings.Theme.Value)
	}
	var theme ompThemeSetting
	if settings.Theme.Kind != 0 {
		if err := settings.Theme.Decode(&theme); err != nil {
			return nil, path, fmt.Errorf("themesync: parse %s: theme: %w", path, err)
		}
	}
	values := map[string]string{}
	for index, value := range []*string{theme.Dark, theme.Light} {
		if value != nil {
			values[ompSlots[index]] = *value
		}
	}
	return values, path, nil
}

// ompConfig runs `omp config {args}` on home. omp is the one writer of its
// config.yml: it re-reads the file under its own lock, so neither this write
// nor one a running omp makes meanwhile is lost. An empty OMP_PROFILE keeps
// an inherited profile from moving omp off home.
func (s *session) ompConfig(ctx context.Context, home string, args ...string) error {
	descriptor := engine.MustLookup(engine.OMP)
	command := "omp config " + strings.Join(args, " ")
	binary, err := s.env.Runner.LookPath(descriptor.Binary)
	if err != nil {
		return fmt.Errorf(
			"themesync: %s (%s): put omp on PATH, or set it in config.yml by hand: %w",
			command,
			home,
			err,
		)
	}
	ctx, cancel := context.WithTimeout(ctx, ompConfigTimeout)
	defer cancel()
	result, err := s.env.Runner.Run(ctx, append([]string{binary, "config"}, args...), deps.RunOptions{
		Env: append(os.Environ(), descriptor.HomeEnv+"="+home, "OMP_PROFILE="), Dir: home, ProcessGroup: true,
	})
	if err != nil {
		return fmt.Errorf("themesync: %s (%s): %w", command, home, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("themesync: %s (%s) exited %d: %s", command, home, result.ExitCode,
			strings.TrimSpace(string(result.Stderr)))
	}
	return nil
}
