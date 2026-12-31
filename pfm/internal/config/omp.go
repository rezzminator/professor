package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// OMPPrefs is omp's launch posture, one fleet-wide as OpenCode's is.
type OMPPrefs struct {
	Binary string
	// Settings is omp.settings, nil when unset; a null leaves pfm's own value of that key unset.
	Settings map[string]any
}

// OMP is OMPPrefs under the engine's own name, as OpenCode is.
type OMP = OMPPrefs

// OMPAccount is one omp login: Home is its agent directory. Account 1 is omp's
// own directory, there when that is in use at load time or omp.homes names more
// accounts; each of those keeps a login of its own beside account 1's chats
// (the installer's wireOMPAccounts).
type OMPAccount struct {
	ID   int
	Home string
}

type rawOMP struct {
	Binary *string       `json:"binary,omitempty"`
	Homes  *[]rawOMPHome `json:"homes,omitempty"`

	Settings json.RawMessage `json:"settings,omitempty"`
}

// rawOMPHome is an account beside account 1; without a home it is omp's profile
// of that number, so `omp --profile N` typed by hand is the same login.
type rawOMPHome struct {
	ID   int    `json:"id"`
	Home string `json:"home,omitempty"`
}

// discoverOMP is the implicit omp account under home, or why its directory
// could not be looked at.
func discoverOMP(home string) ([]OMPAccount, []AccountSkip) {
	agent := implicitAccountHome(pfmengine.OMP, home)
	exists, err := ompStoreExists(agent)
	if err != nil {
		return nil, []AccountSkip{{ConfigDir: agent, Reason: fmt.Sprintf("omp discovery failed: %v", err)}}
	}
	if !exists {
		return nil, nil
	}
	return []OMPAccount{{ID: 1, Home: agent}}, nil
}

// ompAccountsWith is existing, discovery's account 1 or none, and the accounts
// omp.homes names, by id.
func ompAccountsWith(existing []OMPAccount, values []rawOMPHome, home, path string) ([]OMPAccount, error) {
	if len(values) == 0 {
		return existing, nil
	}
	accounts := []OMPAccount{{ID: 1, Home: filepath.Clean(implicitAccountHome(pfmengine.OMP, home))}}
	for index, value := range values {
		scope := fmt.Sprintf("config %s: omp.homes[%d]", path, index)
		if value.ID < 2 {
			return nil, fmt.Errorf("%s.id must be 2 or more: account 1 is omp's own directory", scope)
		}
		agent := filepath.Join(home, ".omp", "profiles", strconv.Itoa(value.ID), "agent")
		if value.Home != "" {
			expanded, err := expandHomePath(value.Home, home)
			if err != nil {
				return nil, fmt.Errorf("%s.home: %w", scope, err)
			}
			agent = expanded
		}
		for _, account := range accounts {
			if account.ID == value.ID {
				return nil, fmt.Errorf("%s duplicates id %d", scope, value.ID)
			}
			if account.Home == agent {
				return nil, fmt.Errorf("%s.home is omp account %d's", scope, account.ID)
			}
		}
		accounts = append(accounts, OMPAccount{ID: value.ID, Home: agent})
	}
	slices.SortFunc(accounts, func(left, right OMPAccount) int { return left.ID - right.ID })
	return accounts, nil
}

// ompRoots is roots and the home of each account they lack: a chat on such an
// account names its files by that home.
func ompRoots(roots []string, accounts []OMPAccount) []string {
	all := slices.Clone(roots)
	for _, account := range accounts {
		if !slices.ContainsFunc(all, func(root string) bool { return filepath.Clean(root) == account.Home }) {
			all = append(all, account.Home)
		}
	}
	return all
}

// OMPHomes are the agent directories omp uses under home without a config, for
// a caller that loads none. An account of omp.homes links to the first one's
// settings and themes, so what is done there holds for it too.
func OMPHomes(home string) ([]string, error) {
	accounts, skips := discoverOMP(home)
	if len(skips) != 0 {
		return nil, errors.New(skips[0].Reason)
	}
	homes := make([]string, 0, len(accounts))
	for _, account := range accounts {
		homes = append(homes, account.Home)
	}
	return homes, nil
}

// ompStoreExists recognizes an omp agent directory in use: one with a login or
// other state (agent.db), or with sessions. As openCodeStoreExists, an absent
// one is (false, nil) and a failed stat an error.
func ompStoreExists(home string) (bool, error) {
	for name, directory := range map[string]bool{"agent.db": false, "sessions": true} {
		path := filepath.Join(home, name)
		info, err := os.Stat(path)
		if err == nil && info.IsDir() == directory {
			return true, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("inspect %s: %w", path, err)
		}
	}
	return false, nil
}

// applyOMP applies the file's omp block over the defaults already in result.
func applyOMP(result *Config, raw *rawOMP, home string) error {
	if raw == nil {
		return nil
	}
	if raw.Homes != nil {
		accounts, err := ompAccountsWith(result.OMPAccounts, *raw.Homes, home, result.Path)
		if err != nil {
			return err
		}
		result.OMPAccounts = accounts
		result.Sources[engineConfigKey(pfmengine.OMP, engineKeyHomes)] = SourceFile
	}
	if err := applyOMPSettings(result, raw.Settings); err != nil {
		return err
	}
	if raw.Binary == nil {
		return nil
	}
	binary := strings.TrimSpace(*raw.Binary)
	if binary == "" {
		return fmt.Errorf("config %s: omp.binary must be a non-empty command", result.Path)
	}
	result.OMP.Binary = binary
	result.Sources[engineConfigKey(pfmengine.OMP, engineKeyBinary)] = SourceFile
	return nil
}

// marshalOMP writes each key of the omp block only when the file set it, so a
// default file stays readable by a pfm that predates the key.
func marshalOMP(config Config, value map[string]any) {
	block := map[string]any{}
	if config.Source(engineConfigKey(pfmengine.OMP, engineKeyBinary)) == SourceFile {
		block[engineKeyBinary] = config.OMP.Binary
	}
	if config.Source(engineConfigKey(pfmengine.OMP, engineKeyHomes)) == SourceFile {
		homes := []map[string]any{}
		for _, account := range config.OMPAccounts {
			if account.ID != 1 {
				homes = append(homes, map[string]any{"id": account.ID, "home": account.Home})
			}
		}
		block[engineKeyHomes] = homes
	}
	if config.OMP.Settings != nil {
		block["settings"] = config.OMP.Settings
	}
	if len(block) != 0 {
		value[pfmengine.MustLookup(pfmengine.OMP).LongName] = block
	}
}

// OMPAccountByID returns one configured or discovered omp account.
func (config Config) OMPAccountByID(id int) (OMPAccount, bool) {
	for _, account := range config.OMPAccounts {
		if account.ID == id {
			return account, true
		}
	}
	return OMPAccount{}, false
}

// OMPAccountIDs lists every omp account id, in roster order.
func (config Config) OMPAccountIDs() []int {
	result := make([]int, 0, len(config.OMPAccounts))
	for _, account := range config.OMPAccounts {
		result = append(result, account.ID)
	}
	return result
}

// PrimaryOMPAccount is the first omp account's id, or 0 with none.
func (config Config) PrimaryOMPAccount() int {
	if len(config.OMPAccounts) == 0 {
		return 0
	}
	return config.OMPAccounts[0].ID
}

// OMPAccountOwningHome is the id of the omp account whose agent directory is home, 0 when none is.
func (config Config) OMPAccountOwningHome(home string) int {
	for _, account := range config.OMPAccounts {
		if home != "" && filepath.Clean(account.Home) == filepath.Clean(home) {
			return account.ID
		}
	}
	return 0
}
