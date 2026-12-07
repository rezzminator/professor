package engineaccount

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
)

// carriedValues are the variables sudo resets whatever --preserve-env lists (HOME to the
// account's, PATH to secure_path), so they ride as NAME=value words; they hold no secret.
var carriedValues = []string{"HOME", "PATH"}

// envName is a name sudo can preserve; another (a bash function's BASH_FUNC_f%%) is dropped.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ErrRefused is the error every engine start WrapStart refuses for a Refusing pair wraps: a route
// that sees it exits 126, the shell's "found but cannot run".
var ErrRefused = errors.New("refused")

// WrapStart is the one door every engine start passes: binary, its argv (argv[0] included) and the
// env it starts with. With no pair active, or in a process already running as the account, it
// returns binary and argv unchanged; else sudo's path and
//
//	sudo -n -u {account} --preserve-env={every name env sets} HOME={home} PATH={path} {binary} {argv[1:]}
//
// Names travel, never values: sudo-rs ignores -E (it preserves no whole environment), and a value
// in argv is readable by every user through ps. sudo stays the engine's parent and relays each
// catchable signal to it, so a pid pfm tracks as the engine's start is sudo's; the engine's own
// argv[0] becomes binary, an absolute path, since sudo resolves a bare name on its secure_path.
func WrapStart(binary string, argv, env []string) (string, []string, error) {
	if !Wraps() {
		return binary, argv, nil
	}
	pair := activePair()
	switch {
	case pair.refusal != nil:
		return "", nil, fmt.Errorf(
			"start %s: %w, engineAccount names no account to run it as: %w",
			binary,
			ErrRefused,
			pair.refusal,
		)
	case pair.Sudo == "":
		return "", nil, fmt.Errorf("run %s as engine account %s: sudo was not found", binary, pair.Account.Name)
	case !filepath.IsAbs(binary) || strings.Contains(binary, "="):
		return "", nil, fmt.Errorf(
			"run %q as engine account %s: the binary must be an absolute path without '='", binary, pair.Account.Name,
		)
	case len(argv) == 0:
		return "", nil, fmt.Errorf("run %s as engine account %s: empty argv", binary, pair.Account.Name)
	}
	words := []string{pair.Sudo, "-n", "-u", pair.Account.Name}
	var names []string
	values := map[string]string{}
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if _, seen := values[name]; !seen && envName.MatchString(name) {
			names = append(names, name)
		}
		values[name] = value
	}
	if len(names) != 0 {
		words = append(words, "--preserve-env="+strings.Join(names, ","))
	}
	for _, name := range carriedValues {
		if value, set := values[name]; set {
			words = append(words, name+"="+value)
		}
	}
	words = append(append(words, binary), argv[1:]...)
	return pair.Sudo, words, nil
}

// Argv is WrapStart for a caller whose argv[0] is the engine binary's path, as a deps.Runner takes it.
func Argv(argv, env []string) ([]string, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("engine argv is empty")
	}
	_, words, err := WrapStart(argv[0], argv, env)
	return words, err
}

// ShellWords is the door's form for a generated engine shell line, written in front of its
// engine words: " '{pfm}' internal engine-exec --", each word led by a space, or "" when WrapStart
// would change nothing. A line cannot name the variables it sets to sudo, so it re-enters pfm,
// which passes WrapStart with the environment the line built.
func ShellWords() string {
	if !Wraps() {
		return ""
	}
	return " " + cmdparse.Quote(activePair().Pfm) + " internal engine-exec --"
}

// Wraps reports whether WrapStart changes an engine start in this process: a pair is active and
// this process is not already the account.
func Wraps() bool {
	pair := activePair()
	return pair != nil && (pair.refusal != nil || os.Getuid() != pair.Account.UID)
}

// Wrapped reports whether argv is one WrapStart built for the active pair.
func Wrapped(argv []string) bool {
	pair := sharing()
	return pair != nil && len(argv) > 3 && argv[0] == pair.Sudo && pair.Sudo != "" &&
		argv[1] == "-n" && argv[2] == "-u" && argv[3] == pair.Account.Name
}

// KillArgv is the argv that sends sig to target (a pid, or -pgid for a process group) as the
// engine account: the launching user may not signal another uid's process (EPERM), the account
// may. LC_ALL=C keeps kill's "No such process" the words a caller reads.
func KillArgv(target int, sig syscall.Signal) ([]string, error) {
	pair := sharing()
	if pair == nil || pair.Sudo == "" {
		return nil, fmt.Errorf("signal %d as the engine account: no engine account with sudo is active", target)
	}
	return []string{
		pair.Sudo, "-n", "-u", pair.Account.Name, "LC_ALL=C",
		"kill", "-" + strconv.Itoa(int(sig)), "--", strconv.Itoa(target),
	}, nil
}
