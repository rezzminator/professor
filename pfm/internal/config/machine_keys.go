package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// applyMachineKeys sets the machine file's top-level switches on result: installPing, refused
// unless a boolean, and engineAccount, refused unless it names a local account other than root.
func applyMachineKeys(result *Config, raw rawConfig) error {
	if len(raw.InstallPing) != 0 {
		var enabled bool
		if jsonNull(raw.InstallPing) || json.Unmarshal(raw.InstallPing, &enabled) != nil {
			return fmt.Errorf(
				"config %s: %s must be true or false, got %s",
				result.Path,
				KeyInstallPing,
				raw.InstallPing,
			)
		}
		result.InstallPing = enabled
		result.Sources[KeyInstallPing] = SourceFile
	}
	if raw.EngineAccount != nil {
		if *raw.EngineAccount != "" {
			if _, err := engineaccount.FindAccount(*raw.EngineAccount); err != nil {
				return fmt.Errorf("config %s: %s: %w", result.Path, KeyEngineAccount, err)
			}
		}
		result.EngineAccount = *raw.EngineAccount
		result.Sources[KeyEngineAccount] = SourceFile
	}
	return nil
}

// marshalMachineKeys writes the top-level switches into value. installPing is written only when
// the file set it or it is off, and engineAccount only when set, so `pfm config init` writes a
// file a pfm that predates either key still decodes: its loader refuses an unknown key.
func marshalMachineKeys(config Config, value map[string]any) {
	if config.Source(KeyInstallPing) == SourceFile || !config.InstallPing {
		value[KeyInstallPing] = config.InstallPing
	}
	if config.EngineAccount != "" {
		value[KeyEngineAccount] = config.EngineAccount
	}
}

// EngineAccountPair is the engine account config names, nil when engineAccount is unset, and
// engineaccount.Refusing's pair when the file names one it could not load: the
// account, the launching user's uid (the config file's owner, so a pfm running as the account
// knows whom it serves), sudo's path ("" when not found: the door then names it) and pfm, the
// executable a generated engine line re-enters.
func (config Config) EngineAccountPair(pfm string) (*engineaccount.Pair, error) {
	if config.engineAccountRefusal != nil {
		return engineaccount.Refusing(config.engineAccountRefusal, pfm), nil
	}
	if config.EngineAccount == "" {
		return nil, nil
	}
	account, err := engineaccount.FindAccount(config.EngineAccount)
	if err != nil {
		return nil, fmt.Errorf("config %s: %s: %w", config.Path, KeyEngineAccount, err)
	}
	info, err := os.Stat(config.Path)
	if err != nil {
		return nil, fmt.Errorf("config %s: %s: read the launching user from the file's owner: %w",
			config.Path, KeyEngineAccount, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, fmt.Errorf("config %s: %s: the file has no owner to read", config.Path, KeyEngineAccount)
	}
	sudo, err := deps.Resolve("sudo")
	if err != nil {
		sudo = ""
	}
	return &engineaccount.Pair{Account: account, LaunchUID: int(stat.Uid), Sudo: sudo, Pfm: pfm}, nil
}

// UseEngineAccount makes config's engine account this process's (engineaccount.Use) and returns
// the restore; home's installed pfm is what a generated engine line re-enters. A pair it cannot
// build refuses every engine start, never falling back to the launching user.
func (config Config) UseEngineAccount(pfm string) (restore func()) {
	pair, err := config.EngineAccountPair(pfm)
	if err != nil {
		pair = engineaccount.Refusing(err, pfm)
	}
	return engineaccount.Use(pair)
}

// engineAccountRefusal is why no engine may start once loading the config at path failed with
// loadErr and pfm runs on defaults: the file names an engineAccount, and an engine never falls back
// to the launching user. A file it cannot read or parse refuses when its bytes hold the key, since
// whether it names one cannot be told; nil when the file names none.
func engineAccountRefusal(path string, loadErr error) error {
	if path == "" || loadErr == nil {
		return nil
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("config %s: read whether it names %s: %w", path, KeyEngineAccount, err)
	}
	var named struct {
		EngineAccount *string `json:"engineAccount"`
	}
	if json.Unmarshal(content, &named) == nil {
		if named.EngineAccount == nil || *named.EngineAccount == "" {
			return nil
		}
	} else if !bytes.Contains(content, []byte(`"`+KeyEngineAccount+`"`)) {
		return nil
	}
	return fmt.Errorf("%s is set but the config does not load: %w", KeyEngineAccount, loadErr)
}
