package config

import (
	"errors"
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// RosterHome is the engine home behind a roster number: what crosschat's --home takes for --account N.
// A number outside the roster, and a Codex account that is logged out, are refused.
func (config Config) RosterHome(engine pfmengine.ID, account int) (string, error) {
	switch engine {
	case pfmengine.Codex:
		if len(config.CodexAccounts) == 0 {
			return "", errors.New("no Codex accounts configured")
		}
		selected, found := config.CodexAccountByID(account)
		if !found {
			return "", fmt.Errorf("requested Codex account %d is not in the configured roster", account)
		}
		if err := CodexLoginError(selected.Home); err != nil {
			return "", fmt.Errorf("Codex account %d: %w", account, err)
		}
		return selected.Home, nil
	case pfmengine.Claude:
		if len(config.Accounts) == 0 {
			return "", errors.New("no Claude accounts configured")
		}
		selected, found := config.Account(account)
		if !found {
			return "", fmt.Errorf("requested Claude account %d is not in the configured roster", account)
		}
		return selected.ConfigDir, nil
	case pfmengine.OMP:
		if len(config.OMPAccounts) == 0 {
			return "", errors.New("no omp accounts configured")
		}
		selected, found := config.OMPAccountByID(account)
		if !found {
			return "", fmt.Errorf("requested omp account %d is not in the configured roster", account)
		}
		return selected.Home, nil
	}
	return "", fmt.Errorf("%s has no account roster", engine)
}
