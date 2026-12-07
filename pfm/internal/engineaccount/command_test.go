package engineaccount_test

import (
	"os"
	"slices"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// otherPair is an active pair whose account is not this process's uid, so WrapStart wraps.
func otherPair() *engineaccount.Pair {
	return &engineaccount.Pair{
		Account:   engineaccount.Account{Name: "pfm-agent", UID: os.Getuid() + 1, GID: 4242},
		LaunchUID: os.Getuid(),
		Sudo:      "/usr/bin/sudo",
		Pfm:       "/opt/fixture/u/.local/bin/pfm",
	}
}

func TestCommandLeavesTheStartUnchangedWithoutAWrappingPair(t *testing.T) {
	argv := []string{"claude", "--resume", "x"}
	env := []string{"HOME=/opt/fixture/u", "PATH=/bin"}
	self := otherPair()
	self.Account.UID = os.Getuid()
	for _, test := range []struct {
		name string
		pair *engineaccount.Pair
	}{{"no pair", nil}, {"already the account", self}} {
		use(t, test.pair)
		path, got, err := engineaccount.WrapStart("/opt/claude", argv, env)
		if err != nil || path != "/opt/claude" || !slices.Equal(got, argv) {
			t.Errorf("%s: WrapStart = %q %q %v, want /opt/claude %q", test.name, path, got, err, argv)
		}
		if words := engineaccount.ShellWords(); words != "" {
			t.Errorf("%s: ShellWords = %q, want empty", test.name, words)
		}
	}
}

func TestCommandWrapsTheEngineInSudoCarryingNamesNotValues(t *testing.T) {
	use(t, otherPair())
	env := []string{
		"HOME=/opt/fixture/u", "PATH=/old", "SECRET=s3", "BASH_FUNC_f%%=() { :; }", "PATH=/bin:/usr/bin", "TERM=xterm",
	}
	path, got, err := engineaccount.WrapStart("/opt/claude", []string{"claude", "--resume", "x"}, env)
	want := []string{
		"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=HOME,PATH,SECRET,TERM",
		"HOME=/opt/fixture/u", "PATH=/bin:/usr/bin", "/opt/claude", "--resume", "x",
	}
	if err != nil || path != "/usr/bin/sudo" || !slices.Equal(got, want) {
		t.Fatalf("WrapStart = %q %q %v, want /usr/bin/sudo %q", path, got, err, want)
	}
	if !engineaccount.Wrapped(got) || engineaccount.Wrapped([]string{"/opt/claude", "-n", "-u", "pfm-agent"}) {
		t.Fatalf("Wrapped told the sudo argv %q and a plain argv apart wrongly", got)
	}
	argv, err := engineaccount.Argv([]string{"/opt/codex", "app-server"}, nil)
	if want := []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "/opt/codex", "app-server"}; err != nil ||
		!slices.Equal(argv, want) {
		t.Fatalf("Argv = %q %v, want %q", argv, err, want)
	}
	if words := engineaccount.ShellWords(); words != " '/opt/fixture/u/.local/bin/pfm' internal engine-exec --" {
		t.Fatalf("ShellWords = %q", words)
	}
}

func TestCommandRefusesWhatSudoCannotRun(t *testing.T) {
	noSudo := otherPair()
	noSudo.Sudo = ""
	for _, test := range []struct {
		name, binary, want string
		pair               *engineaccount.Pair
	}{
		{"no sudo", "/opt/claude", "run /opt/claude as engine account pfm-agent: sudo was not found", noSudo},
		{
			"bare name", "claude",
			`run "claude" as engine account pfm-agent: the binary must be an absolute path without '='`, otherPair(),
		},
		{
			"assignment", "/opt/A=b",
			`run "/opt/A=b" as engine account pfm-agent: the binary must be an absolute path without '='`, otherPair(),
		},
	} {
		use(t, test.pair)
		if _, _, err := engineaccount.WrapStart(test.binary, []string{test.binary}, nil); err == nil ||
			err.Error() != test.want {
			t.Errorf("%s: WrapStart error = %v, want %q", test.name, err, test.want)
		}
	}
}

func TestKillArgvSignalsAsTheAccount(t *testing.T) {
	use(t, nil)
	if _, err := engineaccount.KillArgv(42, syscall.SIGTERM); err == nil ||
		err.Error() != "signal 42 as the engine account: no engine account with sudo is active" {
		t.Fatalf("KillArgv with no pair: %v", err)
	}
	use(t, otherPair())
	got, err := engineaccount.KillArgv(-42, syscall.SIGKILL)
	want := []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "LC_ALL=C", "kill", "-9", "--", "-42"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("KillArgv = %q %v, want %q", got, err, want)
	}
}
