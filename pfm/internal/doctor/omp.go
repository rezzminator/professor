package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// printOMPStoreDoctor says of each omp account whether its session files can be listed and their headers read. An
// account with no session yet is healthy. One beside account 1 that holds chats or settings apart from it is a
// warning: its chats are then its own, and a chat cannot be moved to it.
func printOMPStoreDoctor(stdout io.Writer, machine config.Config) int {
	if len(machine.OMPAccounts) == 0 {
		fmt.Fprintln(stdout, "doctor: omp store=absent")
		return 0
	}
	warnings := 0
	for _, account := range machine.OMPAccounts {
		sessions, faults := transcript.OMPSessions([]string{account.Home})
		for _, path := range sessions {
			if _, err := transcript.ReadOMPHead(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				faults = append(faults, err)
			}
		}
		if len(faults) != 0 {
			warnings += printRow(stdout, "doctor: omp store=unhealthy account=%d unreadable=%d error=%v\n",
				account.ID, len(faults), faults[0])
			continue
		}
		if apart := installer.OMPApart(machine.OMPAccounts[0].Home, account.Home); len(apart) != 0 {
			warnings += printRow(stdout, "doctor: omp store=apart account=%d home=%s entries=%s — fix: "+
				"pfm install --yes links each that is missing; one with files of its own is yours to merge "+
				"into %s first\n", account.ID, account.Home, strings.Join(apart, ","), machine.OMPAccounts[0].Home)
			continue
		}
		fmt.Fprintf(stdout, "doctor: omp store=healthy account=%d\n", account.ID)
	}
	return warnings
}

// printOMPCallmeterDoctor says of each omp extensions folder whether callmeter's extension, which records omp's
// chats, is in it. A host without omp or callmeter prints nothing; a callmeter that does not know omp yet is no
// warning, and one whose binary is not in place is the plugin's own row.
func printOMPCallmeterDoctor(
	ctx context.Context, stdout io.Writer, runtime config.Runtime, dependencies Dependencies,
	claudeEnv map[string]string, claudeDirs []string,
) int {
	var homes []string
	for _, account := range runtime.Config.OMPAccounts {
		homes = append(homes, account.Home)
	}
	if len(homes) == 0 {
		return 0
	}
	callmeter, err := installer.FindCallmeter(
		installer.ClaudePluginEnvironment(dependencies.Env, claudeEnv), runtime.Paths.Home, claudeDirs,
	)
	if err == nil && (callmeter.Root == "" || paths.ExecutableFile(callmeter.Binary) != nil) {
		return 0
	}
	known := false
	if err == nil {
		known, err = installer.CallmeterKnowsOMP(ctx, dependencies.Runner, callmeter.Binary)
	}
	if err != nil {
		return printRow(stdout, "doctor: omp callmeter=unknown error=%q\n", err.Error())
	}
	if !known {
		fmt.Fprintf(
			stdout,
			"doctor: omp callmeter=unsupported: callmeter %s does not record omp chats\n",
			callmeter.Version,
		)
		return 0
	}
	warnings := 0
	for _, home := range installer.OMPExtensionHomes(homes) {
		path := installer.CallmeterOMPExtension(home)
		switch _, err := os.Stat(path); {
		case err == nil:
			fmt.Fprintf(stdout, "doctor: omp callmeter=installed path=%s\n", path)
		case errors.Is(err, fs.ErrNotExist):
			warnings += printRow(
				stdout,
				"doctor: omp callmeter=missing path=%s: omp chats are not recorded — fix: %s\n",
				path,
				installer.ClaudePluginRepair,
			)
		default:
			warnings += printRow(stdout, "doctor: omp callmeter=unknown error=%q\n", err.Error())
		}
	}
	return warnings
}
