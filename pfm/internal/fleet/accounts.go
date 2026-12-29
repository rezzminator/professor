package fleet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/crosschatsettings"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

// PrimaryAccount resolves the fleet DB's meta row first, then the
// ~/.claude-primary mirror, and maps anything off the roster to the implicit
// account.
//
// Reading the mirror alone is how the picker came up showing a different
// account from the one the launchers used: primary-set writes both, but a
// database restored without the file, or a file left behind by a rollback,
// makes them disagree, and only one of the two is authoritative.
//
// A lookup failure (the database exists but cannot be read) is returned, not
// folded into "no primary set": that fallback silently answered a shared-db
// outage with the roster's first configured account, which reads identically
// to an operator who never set one.
func PrimaryAccount(values paths.Values, configs ...pfmconfig.Config) (int, error) {
	machine := pfmconfig.Defaults(values.Home, values.Roots[pfmengine.Claude])
	if len(configs) != 0 {
		machine = configs[0]
	}
	account, found, err := fleetdb.ClaudePrimaryAccount(context.Background(), values)
	if err != nil {
		return 0, fmt.Errorf("read primary account: %w", err)
	}
	if found {
		if _, exists := machine.Account(account); exists {
			return account, nil
		}
	}
	return machine.ImplicitAccount(), nil
}

// PrimaryAccountOrImplicit is the fleet's one primary-account decision for every
// launcher, installer and scan: the fleet primary, else, when the store cannot
// be read, the implicit account returned beside the read error, so the caller
// says it stood in and never stops on it.
func PrimaryAccountOrImplicit(values paths.Values, machine pfmconfig.Config) (int, error) {
	id, err := PrimaryAccount(values, machine)
	if err != nil {
		return machine.ImplicitAccount(), err
	}
	return id, nil
}

// SetPrimaryAccount validates the operator-facing roster before committing
// the fleet DB row, the statusline mirror and the default of crosschat's
// settings, which install wrote, as one reported operation.
func SetPrimaryAccount(values paths.Values, machine pfmconfig.Config, account int) error {
	if _, found := machine.Account(account); !found {
		return fmt.Errorf("primary account %d is not in the configured roster", account)
	}
	if err := fleetdb.SetClaudePrimaryAccount(
		context.Background(), values, account, clock.Real.Now().Unix(),
	); err != nil {
		return err
	}
	part := crosschatsettings.PartOf(paths.OSEnv{}, values, machine, account)
	if _, err := os.Stat(part.Path); errors.Is(err, fs.ErrNotExist) {
		return nil // pfm install has written none yet
	}
	if _, err := part.Sync(); err != nil {
		return fmt.Errorf(
			"primary account %d is set, but chats the chat tools start keep the old one: %w",
			account,
			err,
		)
	}
	return nil
}

// CurrentSocket is the tmux socket name of the calling process's own server
// ($TMUX), or "" outside tmux.
func CurrentSocket() string {
	return CurrentSocketFrom(paths.OSEnv{})
}

// CurrentSocketFrom applies the TMUX parsing rule over an injected environment.
func CurrentSocketFrom(env paths.Env) string {
	value := resolve.CallerEnvironmentFrom(env).TmuxSocket()
	if value == "" {
		return ""
	}
	return filepath.Base(value)
}

func claudeSeats(accounts []pfmconfig.Account) []compose.ClaudeSeat {
	seats := make([]compose.ClaudeSeat, 0, len(accounts))
	for _, account := range accounts {
		seats = append(seats, compose.ClaudeSeat{
			Account: account.ID, ConfigDir: account.ConfigDir,
		})
	}
	return seats
}

func codexAccountRoots(accounts []pfmconfig.CodexAccount) []compose.AccountRoot {
	result := make([]compose.AccountRoot, 0, len(accounts))
	for _, account := range accounts {
		result = append(result, compose.AccountRoot{Account: account.ID, Path: account.Home})
	}
	return result
}
