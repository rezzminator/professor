// Package engineaccount runs every engine process (Claude Code, Codex, OpenCode) as another,
// non-root OS account, pfm.config.json's engineAccount, while pfm itself, tmux, Herdr and the
// seat-host stay the launching user. The engine keeps the launching user's HOME and config; the
// host grants the account access through the account's group and ACLs. With no engineAccount no
// pair is active, and every answer here is the one pfm gave before the key existed.
//
// Entry points:
//   - FindAccount validates an engineAccount value (UseLookup, its test seam); Use makes a Pair, or
//     Refusing's fail-closed one, this process's (cmd/pfm, once).
//   - command.go: WrapStart and Argv, the one door turning an engine start into the run-as-account
//     start, ErrRefused its fail-closed error; ShellWords, its form for a generated shell line;
//     Wraps; Wrapped; KillArgv.
//   - trust.go: Owns, Trusted, LaunchUID, Exposed, Leaks, PrivateDir, PrivateFile and
//     SharePrivateFile, the one ownership rule for the files and processes the pair shares;
//     TmuxGrantee and ShareSocket, the access each of the pair grants the other to a socket it serves.
package engineaccount

import (
	"fmt"
	"os/user"
	"strconv"
	"sync"
)

// Account is a resolved local account.
type Account struct {
	Name     string
	UID, GID int
}

// Pair is an active engine account: the account, the launching user's uid (the owner of the
// config file that names the account), and the sudo and pfm executables its doors run. Sudo is
// empty when sudo was not found; WrapStart then refuses with that reason.
type Pair struct {
	Account   Account
	LaunchUID int
	Sudo      string
	Pfm       string
	// refusal, set by Refusing, refuses every engine start: no account to run it as.
	refusal error
}

// Refusing is the pair of a config that names an engineAccount pfm could not load: every engine
// start fails with why, never falling back to the launching user, and nothing else is shared.
// pfm is the executable a generated engine line re-enters, so the line fails there too.
func Refusing(why error, pfm string) *Pair { return &Pair{Pfm: pfm, refusal: why} }

// sharing is the active pair when it shares an account, nil when none is active or it refuses.
func sharing() *Pair {
	if pair := activePair(); pair != nil && pair.refusal == nil {
		return pair
	}
	return nil
}

var (
	activeMu sync.RWMutex
	active   *Pair
	// lookupUser is the account database read; UseLookup swaps it so a test reads no host file.
	lookupUser = user.Lookup
	// lookupUserID is the account database read by uid; UseLookupID swaps it.
	lookupUserID = user.LookupId
)

// FindAccount resolves name, an engineAccount value, to a local account. A name no local account
// has, or one of uid 0, is an error: the engine never runs as root.
func FindAccount(name string) (Account, error) {
	activeMu.RLock()
	lookup := lookupUser
	activeMu.RUnlock()
	found, err := lookup(name)
	if err != nil {
		return Account{}, fmt.Errorf("%q is not a local account: %w", name, err)
	}
	uid, err := strconv.Atoi(found.Uid)
	if err != nil {
		return Account{}, fmt.Errorf("account %q has uid %q, not a number: %w", name, found.Uid, err)
	}
	if uid == 0 {
		return Account{}, fmt.Errorf("%q is uid 0: the engine never runs as root", name)
	}
	gid, err := strconv.Atoi(found.Gid)
	if err != nil {
		return Account{}, fmt.Errorf("account %q has gid %q, not a number: %w", name, found.Gid, err)
	}
	return Account{Name: found.Username, UID: uid, GID: gid}, nil
}

// Use makes pair this process's engine account (nil: none) and returns the restore of the one
// before. cmd/pfm calls it once per run from the machine config; a test passes the restore to
// t.Cleanup.
func Use(pair *Pair) (restore func()) {
	activeMu.Lock()
	previous := active
	active = pair
	activeMu.Unlock()
	return func() {
		activeMu.Lock()
		active = previous
		activeMu.Unlock()
	}
}

// UseLookup makes lookup the account database Lookup reads and returns the restore of the one
// before: the seam a test fakes accounts through.
func UseLookup(lookup func(name string) (*user.User, error)) (restore func()) {
	activeMu.Lock()
	previous := lookupUser
	lookupUser = lookup
	activeMu.Unlock()
	return func() {
		activeMu.Lock()
		lookupUser = previous
		activeMu.Unlock()
	}
}

func activePair() *Pair {
	activeMu.RLock()
	defer activeMu.RUnlock()
	return active
}

// UseLookupID makes lookup the by-uid account database read and returns the restore of the one
// before: TmuxGrantee's seam.
func UseLookupID(lookup func(uid string) (*user.User, error)) (restore func()) {
	activeMu.Lock()
	previous := lookupUserID
	lookupUserID = lookup
	activeMu.Unlock()
	return func() {
		activeMu.Lock()
		lookupUserID = previous
		activeMu.Unlock()
	}
}
