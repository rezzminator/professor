package statusline

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/sky"
)

func fleetSegment(runtime Runtime) string {
	counts, err := fleetCountsWithError(runtime)
	if err != nil {
		fmt.Fprintf(runtime.Warn, "statusline: %v\n", err)
		return cWarn + "fleet!" + reset
	}
	return sky.SnapshotCounts(counts)
}
