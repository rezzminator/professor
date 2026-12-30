package doctor

import (
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// printOMPStoreDoctor says of each omp account whether its session files can be listed and their headers read. An
// account with no session yet is healthy.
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
		fmt.Fprintf(stdout, "doctor: omp store=healthy account=%d\n", account.ID)
	}
	return warnings
}
