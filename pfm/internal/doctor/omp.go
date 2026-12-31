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
	"github.com/rezzminator/professor/pfm/internal/deps"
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

// printOMPHomesDoctor prints what pfm install puts into each omp home: its ordered settings and callmeter's extension.
func printOMPHomesDoctor(
	ctx context.Context, stdout io.Writer, runtime config.Runtime, dependencies Dependencies,
	claudeEnv map[string]string, claudeDirs []string,
) int {
	return printOMPSettingsDoctor(ctx, stdout, runtime.Config, dependencies.Runner) +
		printOMPCallmeterDoctor(ctx, stdout, runtime, dependencies, claudeEnv, claudeDirs)
}

// printOMPSettingsDoctor says of each omp home whether it holds what omp.settings orders, and names each key that
// does not; a value may be a credential, so none is printed. An omp.settings that orders nothing prints nothing.
func printOMPSettingsDoctor(ctx context.Context, stdout io.Writer, machine config.Config, runner deps.Runner) int {
	ordered := 0
	for _, value := range machine.OMP.Settings {
		if value != nil {
			ordered++
		}
	}
	if ordered == 0 {
		return 0
	}
	warnings := 0
	for _, home := range installer.OMPSettingsHomes(ompAccountHomes(machine)) {
		differ, err := installer.OMPSettingsDiffer(ctx, runner, machine.OMP.Binary, home, machine.OMP.Settings)
		switch {
		case err != nil:
			warnings += printRow(stdout, "doctor: omp settings=unknown home=%s error=%q\n", home, err.Error())
		case len(differ) != 0:
			warnings += printRow(stdout, "doctor: omp settings=differ home=%s keys=%s: not what omp.settings orders — "+
				"fix: %s\n", home, strings.Join(differ, ","), installer.ClaudePluginRepair)
		default:
			fmt.Fprintf(stdout, "doctor: omp settings=ordered home=%s keys=%d\n", home, ordered)
		}
	}
	return warnings
}

func ompAccountHomes(machine config.Config) []string {
	homes := make([]string, 0, len(machine.OMPAccounts))
	for _, account := range machine.OMPAccounts {
		homes = append(homes, account.Home)
	}
	return homes
}

// printOMPCallmeterDoctor says of each omp extensions folder whether callmeter's extension, which records omp's
// chats, is in it. A host without omp or callmeter prints nothing; a callmeter that does not know omp yet is no
// warning, and one whose binary is not in place is the plugin's own row.
func printOMPCallmeterDoctor(
	ctx context.Context, stdout io.Writer, runtime config.Runtime, dependencies Dependencies,
	claudeEnv map[string]string, claudeDirs []string,
) int {
	homes := ompAccountHomes(runtime.Config)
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
