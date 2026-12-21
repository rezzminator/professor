package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/link"
)

// remoteUpdater is this machine as the target of a link's update: its clone and its own pfm. The
// binary is read before the rebuild swaps it, a replaced file's " (deleted)" suffix dropped.
func remoteUpdater(runtime commandRuntime, stderr io.Writer) link.Updater {
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal link: this pfm's executable: %v\n", err)
	}
	return link.Updater{
		Runner: commandRunner,
		Repo:   resolveInstallSourceRepo(runtime.Paths.Home, stderr),
		PFM:    strings.TrimSuffix(executable, " (deleted)"),
	}
}
