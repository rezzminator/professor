package claudelaunch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// PluginLogDirEnv is the settings.json env key naming the folder the
// marketplace plugins write their logs under, {value}/{plugin}/{errors,
// warnings,info,debug}.jsonl; with it unset each plugin falls back to
// ~/.local/state/{plugin}/logs/.
const PluginLogDirEnv = "PLUGIN_LOG_DIR"

// PluginLogEnvSetting is one Claude config dir's PluginLogDirEnv. Settings is
// its settings.json path and Physical the file that path resolves to: config
// dirs whose settings.json links to one file share it. Absent says the file,
// its env object or the key is not there, or the value is empty; Err says the
// file could not be read or parsed, or env or the value is not the JSON type
// Claude Code reads — never an absent value.
type PluginLogEnvSetting struct {
	Dir      string
	Settings string
	Physical string
	Value    string
	Absent   bool
	Err      error
}

// ReadPluginLogEnv reads PluginLogDirEnv from the settings.json of every dir,
// in order, a dir named twice once. Each physical file is read once and its
// answer given to every dir resolving to it. extraSettings adds exact ledger
// paths, whose physical filename may differ from settings.json.
func ReadPluginLogEnv(dirs []string, extraSettings ...string) []PluginLogEnvSetting {
	type answer struct {
		value  string
		absent bool
		err    error
	}
	read := map[string]answer{}
	seen := map[string]bool{}
	files := make([]string, 0, len(dirs)+len(extraSettings))
	for _, dir := range dirs {
		files = append(files, filepath.Join(dir, "settings.json"))
	}
	files = append(files, extraSettings...)
	settings := make([]PluginLogEnvSetting, 0, len(files))
	for _, path := range files {
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		setting := PluginLogEnvSetting{Dir: filepath.Dir(path), Settings: path}
		setting.Physical = setting.Settings
		if _, err := os.Lstat(setting.Settings); errors.Is(err, fs.ErrNotExist) {
			setting.Absent = true
			settings = append(settings, setting)
			continue
		} else if err != nil {
			setting.Err = fmt.Errorf("inspect %s: %w", setting.Settings, err)
			settings = append(settings, setting)
			continue
		}
		physical, err := filepath.EvalSymlinks(setting.Settings)
		if err != nil {
			setting.Err = fmt.Errorf("resolve %s: %w", setting.Settings, err)
			settings = append(settings, setting)
			continue
		}
		setting.Physical = physical
		got, ok := read[physical]
		if !ok {
			got.value, got.absent, got.err = readPluginLogDir(physical)
			read[physical] = got
		}
		setting.Value, setting.Absent, setting.Err = got.value, got.absent, got.err
		settings = append(settings, setting)
	}
	return settings
}

// readPluginLogDir is the PluginLogDirEnv value in the settings file at path,
// which must be a regular file: a FIFO or a device would block or never end.
func readPluginLogDir(path string) (string, bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false, fmt.Errorf("inspect %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s is not a regular file", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("read %s: %w", path, err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(raw, &document); err != nil {
		return "", false, fmt.Errorf("parse %s: %w", path, err)
	}
	envRaw, ok := document["env"]
	if !ok || string(envRaw) == "null" {
		return "", true, nil
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal(envRaw, &env); err != nil {
		return "", false, fmt.Errorf("%s: env is not an object: %w", path, err)
	}
	valueRaw, ok := env[PluginLogDirEnv]
	if !ok {
		return "", true, nil
	}
	var decoded any
	decoder := json.NewDecoder(bytes.NewReader(valueRaw))
	decoder.UseNumber() // a number beyond float64 stays text for EnvText instead of failing the file
	if err := decoder.Decode(&decoded); err != nil {
		return "", false, fmt.Errorf("%s: env.%s: %w", path, PluginLogDirEnv, err)
	}
	value, _, err := ScalarEnvText(decoded)
	if err != nil {
		return "", false, fmt.Errorf("%s: env.%s: %w", path, PluginLogDirEnv, err)
	}
	if value == "" {
		return "", true, nil
	}
	return value, false, nil
}

// PluginLogEnv is the PluginLogDirEnv assignment a launch whose engine reads no
// Claude settings.json (Codex, OpenCode) adds, and with a nil environ the one the
// OpenCode plugin install stages carries into a chat typed by hand, so the plugins it starts log
// where the Claude chats do: environ's own absolute value wins; else the first
// absolute value the settings.json of configDirs sets (ReadPluginLogEnv), the
// value install writes into every Claude account; else none. err names a
// relative launching value, or a settings file that could not be read or set an
// object, a list or a relative value, while no source gave a value: the launch
// adds none and its plugins keep their fallback folder.
func PluginLogEnv(environ, configDirs []string) ([]string, error) {
	var failure error
	// The first entry is the one getenv reads.
	for _, entry := range environ {
		if name, value, _ := strings.Cut(entry, "="); name == PluginLogDirEnv {
			if filepath.IsAbs(value) {
				return []string{entry}, nil
			}
			if value != "" {
				// A relative folder would resolve against each chat's cwd.
				failure = fmt.Errorf("launching environment: %s %q is not absolute", PluginLogDirEnv, value)
			}
			break
		}
	}
	for _, setting := range ReadPluginLogEnv(configDirs) {
		if setting.Err == nil && setting.Value != "" && !filepath.IsAbs(setting.Value) {
			// A relative folder would resolve against each chat's cwd; install writes only absolute ones.
			setting.Err = fmt.Errorf("%s: env.%s %q is not absolute", setting.Settings, PluginLogDirEnv, setting.Value)
		}
		if setting.Err == nil && setting.Value != "" {
			return []string{PluginLogDirEnv + "=" + setting.Value}, nil
		}
		if setting.Err != nil && failure == nil {
			failure = setting.Err
		}
	}
	return nil, failure
}
