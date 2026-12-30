package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// hasValidCodexCredentials uses the launch validator's supported login modes
// for default-home discovery. A logged-out home is absence; an unreadable or
// malformed credential/config file remains an explicit discovery error.
func hasValidCodexCredentials(home string) (bool, error) {
	err := CodexLoginError(home)
	if errors.Is(err, ErrCodexLoggedOut) {
		return false, nil
	}
	return err == nil, err
}

// ErrCodexLoggedOut identifies a Codex home with no runtime login.
var ErrCodexLoggedOut = errors.New("codex home is logged out")

type codexLoggedOutError struct {
	path string
}

func (err codexLoggedOutError) Error() string {
	return err.path +
		" must contain tokens.access_token with tokens.account_id, or OPENAI_API_KEY — run codex login"
}

func (err codexLoggedOutError) Is(target error) bool { return target == ErrCodexLoggedOut }

// CodexLoginError checks runtime login state for a configured Codex home.
// Configuration loading validates the home's shape, not its credentials.
func CodexLoginError(home string) error {
	path := filepath.Join(home, "auth.json")
	body, err := os.ReadFile(path)
	if err == nil {
		var credentials struct {
			Tokens *struct {
				AccessToken string `json:"access_token"`
				AccountID   string `json:"account_id"`
			} `json:"tokens"`
			OpenAIAPIKey string `json:"OPENAI_API_KEY"`
		}
		if err := json.Unmarshal(body, &credentials); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		validTokens := credentials.Tokens != nil &&
			strings.TrimSpace(credentials.Tokens.AccessToken) != "" &&
			strings.TrimSpace(credentials.Tokens.AccountID) != ""
		if validTokens || strings.TrimSpace(credentials.OpenAIAPIKey) != "" {
			return nil
		}
		return codexLoggedOutError{path: path}
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", path, err)
	}

	configPath := filepath.Join(home, "config.toml")
	body, err = os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return codexLoggedOutError{path: path}
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", configPath, err)
	}
	var preferences struct {
		CLIAuthCredentialsStore string `toml:"cli_auth_credentials_store"`
	}
	if err := toml.Unmarshal(body, &preferences); err != nil {
		return fmt.Errorf("parse %s: %w", configPath, err)
	}
	if preferences.CLIAuthCredentialsStore == "keyring" || preferences.CLIAuthCredentialsStore == "auto" {
		return nil
	}
	return codexLoggedOutError{path: path}
}

// openCodeStoreExists recognizes both a materialized session database and an
// authenticate-only OpenCode data home. The latter is the state produced by a
// subscription login before the first headless session has been written. An
// absent home is the ordinary "no account here" case (false, nil); a stat that
// FAILED is an error the caller surfaces, never folded into that silence.
func openCodeStoreExists(home string) (bool, error) {
	for _, name := range []string{"opencode.db", "auth.json"} {
		path := filepath.Join(home, name)
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				return true, nil
			}
			continue
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("inspect %s: %w", path, err)
		}
	}
	return false, nil
}

// implicitAccountHome is the data home account discovery reads for an engine
// with one implicit account (OpenCode, omp): the engine descriptor's default
// root under home, relocated by the descriptor's own PFM_* jail variable. The
// env read goes through internal/paths — the one place a PFM_* override is
// resolved — so a jailed test never reaches the operator's real store.
func implicitAccountHome(id pfmengine.ID, home string) string {
	descriptor := pfmengine.MustLookup(id)
	root := descriptor.DefaultRoots(home)[0]
	if roots := strings.TrimSpace(paths.EnvOr(descriptor.RootEnv, "")); roots != "" {
		if first := filepath.SplitList(roots); len(first) != 0 && strings.TrimSpace(first[0]) != "" {
			root = filepath.Clean(first[0])
		}
	}
	return root
}
