package hookentry

import (
	"errors"
	"fmt"
	"io"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ClaudeLaunch resolves the real Claude binary before entering the managed
// launcher, keeping binary discovery out of the installed launcher shim.
func ClaudeLaunch(args []string, stdout, stderr io.Writer, runtime config.Runtime, env paths.Env) int {
	if env == nil {
		env = paths.OSEnv{}
	}
	binary, err := installer.ResolveClaudeBinary(
		runtime.Paths.Home,
		runtime.Config.Claude.Binary,
		env.Get("PATH"),
	)
	if errors.Is(err, installer.ErrClaudeBinaryNotFound) {
		fmt.Fprintln(stderr, "pfm claude launcher: no real Claude binary found")
		return 127
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm claude launcher: resolve real Claude binary: %v\n", err)
		return 1
	}

	launchArgs := make([]string, 0, len(args)+3)
	launchArgs = append(launchArgs, "--real", binary, "--")
	launchArgs = append(launchArgs, args...)
	return Launch(launchArgs, stdout, stderr, runtime, env)
}

// launchPrimaryAccount is the launchers' primary-account read: an unreadable
// store launches on the implicit account with a warning, as pfm install does.
func launchPrimaryAccount(runtime config.Runtime, stderr io.Writer) int {
	primary, err := fleet.PrimaryAccountOrImplicit(runtime.Paths, runtime.Config)
	if err != nil {
		fmt.Fprintf(stderr, "pfm: primary account unreadable (%v); launching on account %d\n", err, primary)
	}
	return primary
}
