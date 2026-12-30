package chatrouter

import (
	"fmt"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// BirthAccount is the account a chat of engine is born on: the requested one, else the engine's primary, which
// for Claude is claudePrimary, or the first account of a roster that lacks it. One outside the roster is refused.
func BirthAccount(
	machine pfmconfig.Config, engine pfmengine.ID, requested, claudePrimary int,
) (int, error) {
	account := requested
	if account == 0 {
		account = machine.PrimaryAccountFor(engine, claudePrimary)
	}
	found, refusal := true, "requested %s account %d is not in the configured roster"
	switch engine {
	case pfmengine.Claude:
		_, found = machine.Account(account)
		if !found && requested == 0 && len(machine.Accounts) != 0 {
			return machine.Accounts[0].ID, nil
		}
	case pfmengine.Codex:
		_, found = machine.CodexAccountByID(account)
	case pfmengine.OpenCode:
		_, found = machine.OpenCodeAccountByID(account)
		refusal = "%s account %d is not in the configured roster"
	case pfmengine.OMP:
		_, found = machine.OMPAccountByID(account)
	}
	if !found {
		return 0, fmt.Errorf(refusal, pfmengine.MustLookup(engine).Short, account)
	}
	return account, nil
}
