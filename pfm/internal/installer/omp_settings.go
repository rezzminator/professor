package installer

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// ompSettingsJSON is every omp setting pfm ships, as data: settings holds each
// key's value and why it is set, beforeRecord the values install wrote before it
// kept a record of them (OMPSettingsRecordPath).
//
//go:embed omp_settings.json
var ompSettingsJSON []byte

type ompSettingsFile struct {
	Settings map[string]struct {
		Value  json.RawMessage `json:"value"`
		Reason string          `json:"reason"`
	} `json:"settings"`
	BeforeRecord map[string][]json.RawMessage `json:"beforeRecord"`
}

// ompSettingsShipped is the embedded file, parsed at its first use.
var ompSettingsShipped = sync.OnceValue(func() ompSettingsFile {
	var file ompSettingsFile
	if err := json.Unmarshal(ompSettingsJSON, &file); err != nil {
		panic(fmt.Sprintf("installer: embedded omp_settings.json: %v", err))
	}
	return file
})

// ompSetting is one value install writes; ordered when omp.settings names it,
// which outranks what the home holds.
type ompSetting struct {
	value   json.RawMessage
	ordered bool
}

// ompSettingsEffective is omp.settings over the shipped file: a value replaces
// the key's whole, null leaves the key alone.
func ompSettingsEffective(user map[string]any) (map[string]ompSetting, error) {
	settings := make(map[string]ompSetting, len(ompSettingsShipped().Settings)+len(user))
	for key, shipped := range ompSettingsShipped().Settings {
		settings[key] = ompSetting{value: shipped.Value}
	}
	for key, value := range user {
		if value == nil {
			delete(settings, key)
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode %s.%s: %w", pfmconfig.KeyOMPSettings, key, err)
		}
		settings[key] = ompSetting{value: raw, ordered: true}
	}
	return settings, nil
}

// ompSettingsLayNothing reports whether user over the shipped file is the shipped file.
func ompSettingsLayNothing(user map[string]any) (bool, error) {
	layered, err := ompSettingsEffective(user)
	if err != nil {
		return false, err
	}
	shipped, err := ompSettingsEffective(nil)
	if err != nil {
		return false, err
	}
	return maps.EqualFunc(layered, shipped, func(one, other ompSetting) bool {
		return sameOMPValue(one.value, other.value)
	}), nil
}

// OMPSettingsRecordPath is this host's record of what install last wrote into
// each omp config.yml: its path to key to value.
func OMPSettingsRecordPath(home string) string {
	return filepath.Join(pluginStateDir(home, "pfm"), "omp-settings.json")
}

// wireOMPSettings writes the effective settings into every omp home in use, a
// key of omp.settings always, a shipped one where the home has no value or still
// holds what install wrote last. A key that left both is reset while the home
// holds install's value; uninstall resets every key so.
func (installer *engine) wireOMPSettings(ctx context.Context) error {
	homes := OMPSettingsHomes(installer.ompHomesPresent())
	if len(homes) == 0 {
		return nil
	}
	uninstall := installer.options.Mode == ModeUninstall
	var settings map[string]ompSetting
	if !uninstall {
		var err error
		if settings, err = ompSettingsEffective(installer.options.OMPSettings); err != nil {
			return err
		}
	}
	path := OMPSettingsRecordPath(installer.options.Home)
	record := map[string]map[string]json.RawMessage{}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the omp settings install wrote: %w", err)
	}
	if err == nil {
		if err := json.Unmarshal(raw, &record); err != nil {
			return fmt.Errorf("parse the omp settings install wrote %s: %w", path, err)
		}
	}
	updated := maps.Clone(record)
	var failed error
	for _, home := range homes {
		wrote, recorded := record[ompSettingsPath(home)]
		wrote, err := installer.setOMPSettings(ctx, home, wrote, recorded, settings)
		failed = errors.Join(failed, err)
		switch {
		case uninstall && len(wrote) == 0:
			delete(updated, ompSettingsPath(home))
		case wrote != nil:
			updated[ompSettingsPath(home)] = wrote
		}
	}
	if maps.EqualFunc(record, updated, func(one, other map[string]json.RawMessage) bool {
		return maps.EqualFunc(one, other, sameOMPValue)
	}) {
		return failed
	}
	return errors.Join(failed, installer.change("record the omp settings install wrote in "+path, func() error {
		if len(updated) == 0 {
			return os.Remove(path)
		}
		content, err := json.MarshalIndent(updated, "", "  ")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
		}
		return atomicfile.Write(path, append(content, '\n'), 0o600)
	}))
}

// setOMPSettings brings one home to settings and returns what install wrote in
// it, given what it had written; without a record (recorded false) that is each
// value of beforeRecord the home holds. A key omp refuses fails alone.
func (installer *engine) setOMPSettings(
	ctx context.Context, home string, wrote map[string]json.RawMessage, recorded bool, settings map[string]ompSetting,
) (map[string]json.RawMessage, error) {
	omp := ompCLI{installer.processRunner(), installer.options.OMPBinary}
	held, err := omp.settings(ctx, home, settings)
	if err != nil {
		return wrote, err
	}
	if wrote = maps.Clone(wrote); !recorded {
		wrote = map[string]json.RawMessage{}
		for key, values := range ompSettingsShipped().BeforeRecord {
			if slices.ContainsFunc(values, func(value json.RawMessage) bool { return sameOMPValue(held[key], value) }) {
				wrote[key] = held[key]
			}
		}
	}
	changed := installer.report.Changed
	var failed error
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		setting := settings[key]
		current, set := held[key]
		if sameOMPValue(current, setting.value) {
			continue
		}
		if set && !setting.ordered && !sameOMPValue(current, wrote[key]) {
			installer.skip(fmt.Sprintf("omp %s in %s: keeping your own value", key, home))
			continue
		}
		if err := installer.change(fmt.Sprintf("set omp %s = %s in %s", key, setting.value, home), func() error {
			// After "--", so that a value such as -1 is not read as a flag.
			_, err := omp.run(ctx, home, ompConfig, "set", "--", key, string(setting.value))
			return err
		}); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		wrote[key] = setting.value
	}
	for _, key := range slices.Sorted(maps.Keys(wrote)) {
		if _, kept := settings[key]; kept {
			continue
		}
		if sameOMPValue(held[key], wrote[key]) {
			if err := installer.change(fmt.Sprintf("reset omp %s in %s", key, home), func() error {
				_, err := omp.run(ctx, home, ompConfig, "reset", key)
				return err
			}); err != nil {
				failed = errors.Join(failed, err)
				continue
			}
		}
		delete(wrote, key)
	}
	if failed == nil && len(settings) != 0 && installer.report.Changed == changed {
		installer.ok("omp settings in " + home)
	}
	return wrote, failed
}

// OMPSettingsDiffer names each key of omp.settings whose value in home is another one.
func OMPSettingsDiffer(
	ctx context.Context, runner deps.Runner, binary, home string, user map[string]any,
) ([]string, error) {
	settings, err := ompSettingsEffective(user)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(settings, func(_ string, setting ompSetting) bool { return !setting.ordered })
	if len(settings) == 0 {
		return nil, nil
	}
	held, err := ompCLI{runner, binary}.settings(ctx, home, settings)
	if err != nil {
		return nil, err
	}
	var differ []string
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		if !sameOMPValue(held[key], settings[key].value) {
			differ = append(differ, key)
		}
	}
	return differ, nil
}
