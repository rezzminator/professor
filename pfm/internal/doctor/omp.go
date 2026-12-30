package doctor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/installer"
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
