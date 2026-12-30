package run

import (
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Each engine's run reads its own roster and its own binary, the descriptor's name standing in for an unset one.
func TestConfiguredEngineAccounts(t *testing.T) {
	machine := pfmconfig.Config{
		Accounts:         []pfmconfig.Account{{ID: 1, ConfigDir: "/fixture/cc/1"}},
		CodexAccounts:    []pfmconfig.CodexAccount{{ID: 2, Home: "/fixture/cx"}},
		OpenCodeAccounts: []pfmconfig.OpenCodeAccount{{ID: 3, Home: "/fixture/ox"}},
		OMPAccounts:      []pfmconfig.OMPAccount{{ID: 4, Home: "/fixture/om"}},
		OMP:              pfmconfig.OMP{Binary: " /opt/omp "},
	}
	for _, test := range []struct {
		engine   pfmengine.ID
		binary   string
		accounts []configuredEngineAccount
	}{
		{pfmengine.Claude, "claude", []configuredEngineAccount{{id: 1, configDir: "/fixture/cc/1"}}},
		{pfmengine.Codex, "codex", []configuredEngineAccount{{id: 2, configDir: "/fixture/cx"}}},
		{pfmengine.OpenCode, "opencode", []configuredEngineAccount{{id: 3, configDir: "/fixture/ox"}}},
		{pfmengine.OMP, "/opt/omp", []configuredEngineAccount{{id: 4, configDir: "/fixture/om"}}},
	} {
		binary, accounts := configuredEngineAccounts(Request{Config: machine, Engine: test.engine})
		equal(t, string(test.engine)+" binary", binary, test.binary)
		equal(t, string(test.engine)+" accounts", accounts, test.accounts)
	}
}

func TestConfiguredAccountLookups(t *testing.T) {
	accounts := []configuredEngineAccount{{id: 1, configDir: "/fixture/1"}, {id: 2, configDir: "/fixture/2/"}}
	for directory, want := range map[string]int{"": 0, "/fixture/2": 2, "/fixture/9": 0} {
		equal(t, "account of "+directory, accountIDForConfigDir(accounts, directory), want)
	}
	if got, found := configuredAccountByID(accounts, 2); !found || got != accounts[1] {
		t.Errorf("account 2 = %+v, %v", got, found)
	}
	if got, found := configuredAccountByID(accounts, 9); found || got != (configuredEngineAccount{}) {
		t.Errorf("account 9 = %+v, %v; want none", got, found)
	}
}
