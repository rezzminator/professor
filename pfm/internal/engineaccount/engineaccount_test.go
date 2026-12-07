package engineaccount_test

import (
	"errors"
	"fmt"
	"os/user"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// use activates pair for the test and restores the one before on cleanup.
func use(t *testing.T, pair *engineaccount.Pair) {
	t.Helper()
	t.Cleanup(engineaccount.Use(pair))
}

// fixtureAccounts answers FindAccount from a fixed account table, as user.Lookup does from the host's.
func fixtureAccounts(t *testing.T) {
	t.Helper()
	table := map[string]*user.User{
		"root":      {Username: "root", Uid: "0", Gid: "0"},
		"pfm-agent": {Username: "pfm-agent", Uid: "7002", Gid: "7003"},
		"bad-uid":   {Username: "bad-uid", Uid: "x", Gid: "1"},
	}
	t.Cleanup(engineaccount.UseLookup(func(name string) (*user.User, error) {
		if found, ok := table[name]; ok {
			return found, nil
		}
		return nil, user.UnknownUserError(name)
	}))
}

func TestLookupResolvesOnlyANonRootLocalAccount(t *testing.T) {
	fixtureAccounts(t)
	for _, test := range []struct {
		name, want string
		account    engineaccount.Account
	}{
		{"pfm-no-such-account", `"pfm-no-such-account" is not a local account: user: unknown user pfm-no-such-account`, engineaccount.Account{}},
		{"root", `"root" is uid 0: the engine never runs as root`, engineaccount.Account{}},
		{"bad-uid", `account "bad-uid" has uid "x", not a number: strconv.Atoi: parsing "x": invalid syntax`, engineaccount.Account{}},
		{"pfm-agent", "<nil>", engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003}},
	} {
		got, err := engineaccount.FindAccount(test.name)
		if fmt.Sprint(err) != test.want || got != test.account {
			t.Errorf("FindAccount(%q) = %+v, %v; want %+v, %s", test.name, got, err, test.account, test.want)
		}
	}
}

func TestUseRestoresThePairBefore(t *testing.T) {
	first := &engineaccount.Pair{Account: engineaccount.Account{Name: "first", UID: 7001}, LaunchUID: 7000}
	restoreFirst := engineaccount.Use(first)
	defer restoreFirst()
	restoreSecond := engineaccount.Use(nil)
	if engineaccount.Owns(7000, 7001) {
		t.Fatal("Owns(7000, 7001) with no pair = true, want false")
	}
	restoreSecond()
	if !engineaccount.Owns(7000, 7001) {
		t.Fatal("Owns(7000, 7001) after restoring the first pair = false, want true")
	}
}

// A config naming an engineAccount pfm could not load refuses every engine start, never falling
// back to the launching user; its generated lines still re-enter pfm, which refuses there, and it
// shares nothing: no ownership, no account signal.
func TestRefusingPairRefusesEveryEngineStartAndSharesNothing(t *testing.T) {
	use(
		t,
		engineaccount.Refusing(
			fmt.Errorf(`engineAccount is set but the config does not load: "root" is uid 0`),
			"/opt/fixture/pfm",
		),
	)
	path, argv, err := engineaccount.WrapStart("/opt/fixture/claude", []string{"/opt/fixture/claude"}, nil)
	const want = `start /opt/fixture/claude: refused, engineAccount names no account to run it as: ` +
		`engineAccount is set but the config does not load: "root" is uid 0`
	if fmt.Sprint(err) != want || !errors.Is(err, engineaccount.ErrRefused) || path != "" || argv != nil {
		t.Fatalf("WrapStart = %q %q %v, want refusal %q wrapping ErrRefused", path, argv, err, want)
	}
	if words := engineaccount.ShellWords(); words != " '/opt/fixture/pfm' internal engine-exec --" {
		t.Fatalf("ShellWords = %q, want the engine-exec re-entry", words)
	}
	if engineaccount.Owns(1000, 0) || engineaccount.Owns(0, 1000) || engineaccount.PrivateFile() != 0o600 {
		t.Fatalf("a refusing pair shares ownership: Owns(1000, 0)=%t Owns(0, 1000)=%t PrivateFile=%o",
			engineaccount.Owns(1000, 0), engineaccount.Owns(0, 1000), engineaccount.PrivateFile())
	}
	if _, err := engineaccount.KillArgv(42, 15); err == nil {
		t.Fatal("KillArgv with a refusing pair = nil error, want a refusal")
	}
}
