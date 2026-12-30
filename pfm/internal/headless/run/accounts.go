package run

import (
	"path/filepath"
	"strings"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

type configuredEngineAccount struct {
	id        int
	configDir string
	binary    string
}

func configuredEngineAccounts(request Request) (string, []configuredEngineAccount) {
	var binary string
	var accounts []configuredEngineAccount
	switch request.Engine {
	case pfmengine.Claude:
		binary = strings.TrimSpace(request.Config.Claude.Binary)
		accounts = make([]configuredEngineAccount, 0, len(request.Config.Accounts))
		for _, account := range request.Config.Accounts {
			accounts = append(accounts, configuredEngineAccount{
				id:        account.ID,
				configDir: account.ConfigDir,
				binary:    strings.TrimSpace(request.Config.EffectiveClaude(account.ID).Binary),
			})
		}
	case pfmengine.Codex:
		binary = strings.TrimSpace(request.Config.Codex.Binary)
		accounts = make([]configuredEngineAccount, 0, len(request.Config.CodexAccounts))
		for _, account := range request.Config.CodexAccounts {
			accounts = append(accounts, configuredEngineAccount{
				id:        account.ID,
				configDir: account.Home,
				binary:    strings.TrimSpace(request.Config.EffectiveCodex(account.ID).Binary),
			})
		}
	case pfmengine.OpenCode:
		binary = strings.TrimSpace(request.Config.OpenCode.Binary)
		accounts = make([]configuredEngineAccount, 0, len(request.Config.OpenCodeAccounts))
		for _, account := range request.Config.OpenCodeAccounts {
			accounts = append(accounts, configuredEngineAccount{id: account.ID, configDir: account.Home})
		}
	case pfmengine.OMP:
		binary = strings.TrimSpace(request.Config.OMP.Binary)
		accounts = make([]configuredEngineAccount, 0, len(request.Config.OMPAccounts))
		for _, account := range request.Config.OMPAccounts {
			accounts = append(accounts, configuredEngineAccount{id: account.ID, configDir: account.Home})
		}
	}
	if binary == "" {
		binary = pfmengine.MustLookup(request.Engine).Binary
	}
	return binary, accounts
}

func accountIDForConfigDir(accounts []configuredEngineAccount, configDir string) int {
	if configDir == "" {
		return 0
	}
	want := filepath.Clean(configDir)
	for _, account := range accounts {
		if filepath.Clean(account.configDir) == want {
			return account.id
		}
	}
	return 0
}

func configuredAccountByID(accounts []configuredEngineAccount, id int) (configuredEngineAccount, bool) {
	for _, account := range accounts {
		if account.id == id {
			return account, true
		}
	}
	return configuredEngineAccount{}, false
}
