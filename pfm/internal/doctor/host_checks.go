package doctor

import (
	"fmt"
	"io"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/diskspace"
	"github.com/rezzminator/professor/pfm/internal/hostcheck"
)

func printHostChecks(stdout io.Writer, runtime config.Runtime, now time.Time) (warnings, failures int) {
	rows := hostcheck.RunAll(hostcheck.EnvFor(runtime, now))
	if len(rows) == 0 {
		fmt.Fprintf(stdout, "host-check: ok (%d checks)\n", len(hostcheck.Detectors()))
	}
	for _, row := range rows {
		fmt.Fprint(stdout, row.Render("host-check: "))
	}
	return hostcheck.Count(rows, hostcheck.Warn), hostcheck.Count(rows, hostcheck.Block)
}

// printDiskDoctor prints one row a volume that holds a Claude config dir pfm
// manages or the home, one volume one row: WARN under diskspace.Floor free,
// OK above it, WARN naming the error when it cannot be sized. It returns the
// warnings it printed. The temp dir is left out: on hosts where /tmp is a
// memory-backed tmpfs it always sits under the floor, so it would warn forever.
func printDiskDoctor(stdout io.Writer, filter warningFilter, runtime config.Runtime) int {
	candidates := []string{runtime.Paths.Home}
	for _, account := range runtime.Config.Accounts {
		candidates = append([]string{account.ConfigDir}, candidates...)
	}
	seen := map[uint64]bool{}
	warnings := 0
	for _, path := range candidates {
		if path == "" {
			continue
		}
		volume, err := diskspace.Of(path)
		if err != nil {
			row := fmt.Sprintf("disk: %s: cannot size its volume: %v", path, err)
			warnings += filter.warn(stdout, warnDiskFloor, row, "")
			continue
		}
		if seen[volume.Device] {
			continue
		}
		seen[volume.Device] = true
		if !volume.Low() {
			fmt.Fprintf(
				stdout,
				"disk: %s: %s free of %s\n",
				path,
				diskspace.GB(volume.Free),
				diskspace.GB(volume.Total),
			)
			continue
		}
		warnings += filter.warn(stdout, warnDiskFloor, fmt.Sprintf(
			"disk: %s: %s free of %s, under the %s floor; a full disk stops Claude Code saving transcripts",
			path, diskspace.GB(volume.Free), diskspace.GB(volume.Total), diskspace.GB(diskspace.Floor)), "")
	}
	return warnings
}
