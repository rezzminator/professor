package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// OMPPrefs is omp's launch posture, one fleet-wide as OpenCode's is.
type OMPPrefs struct {
	Binary string
}

// OMP is OMPPrefs under the engine's own name, as OpenCode is.
type OMP = OMPPrefs

// OMPAccount is the implicit single omp seat: Home is its agent directory. It
// exists only when that directory is in use at load time.
type OMPAccount struct {
	ID   int
	Home string
}

type rawOMP struct {
	Binary *string `json:"binary,omitempty"`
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

// OMPHomes are the agent directories of the omp accounts under home, as Load
// discovers them, for a caller that serves a home without loading its config.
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
func applyOMP(result *Config, raw *rawOMP) error {
	if raw == nil || raw.Binary == nil {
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

// marshalOMP writes the omp block only when the file set it, so a default file
// stays readable by a pfm that predates the key.
func marshalOMP(config Config, value map[string]any) {
	if config.Source(engineConfigKey(pfmengine.OMP, engineKeyBinary)) == SourceFile {
		value[pfmengine.MustLookup(pfmengine.OMP).LongName] = map[string]any{engineKeyBinary: config.OMP.Binary}
	}
}

// OMPAccountByID returns the implicit omp seat when its agent directory is in use.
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
