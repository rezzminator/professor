package seatrecipe

import (
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// RecipeAccount names the configured account a seat's launch recipe runs on:
// the one account whose directory the recipe environment's CLAUDE_CONFIG_DIR
// (Codex: CODEX_HOME, omp: PI_CODING_AGENT_DIR) names. false when the environment names no absolute
// directory, none or several configured accounts own it, or the engine has no
// account roster to match, because a guessed account is a launch nobody asked
// for. The one matcher of a restore's account.
func RecipeAccount(machine pfmconfig.Config, engine pfmengine.ID, env []string) (int, bool) {
	directory := recipeDirectory(engine, env)
	homes := make(map[int]string)
	switch engine {
	case pfmengine.Claude:
		for _, account := range machine.Accounts {
			homes[account.ID] = account.ConfigDir
		}
	case pfmengine.Codex:
		for _, account := range machine.CodexAccounts {
			homes[account.ID] = account.Home
		}
	case pfmengine.OMP:
		for _, account := range machine.OMPAccounts {
			homes[account.ID] = account.Home
		}
	}
	if !filepath.IsAbs(directory) {
		return 0, false
	}
	account, matches := 0, 0
	for id, home := range homes {
		if filepath.Clean(home) == filepath.Clean(directory) {
			account = id
			matches++
		}
	}
	if matches != 1 {
		return 0, false
	}
	return account, true
}

// recipeDirectory is the account directory a recipe environment names, "" for
// none or an engine without a roster.
func recipeDirectory(engine pfmengine.ID, env []string) string {
	switch engine {
	case pfmengine.Claude:
		return claudelaunch.ConfigDirFromEnv(env)
	case pfmengine.Codex:
		return lastEnvValue(env, "CODEX_HOME")
	case pfmengine.OMP:
		return lastEnvValue(env, pfmengine.MustLookup(engine).HomeEnv)
	}
	return ""
}

// CodexHomeAccount maps a CODEX_HOME to its configured account id, the first
// account when none matches, 0 when no Codex account is configured.
func CodexHomeAccount(machine pfmconfig.Config, home string) int {
	if len(machine.CodexAccounts) == 0 {
		return 0
	}
	cleaned := filepath.Clean(home)
	for _, account := range machine.CodexAccounts {
		if cleaned == filepath.Clean(account.Home) {
			return account.ID
		}
	}
	return machine.CodexAccounts[0].ID
}
