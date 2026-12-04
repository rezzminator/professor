package statusline

import (
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/diskspace"
)

// diskAlarm is line 1's first segment, "⚠ disk 18 GB free" in red, when the
// volume holding the chat's transcript (else its Claude config dir, else the
// home) has less than diskspace.Floor free; "" otherwise. A volume that
// cannot be sized draws nothing and writes one diagnostic line.
func diskAlarm(runtime Runtime, data input) string {
	path := data.TranscriptPath
	if path == "" {
		path = runtime.ConfigDir
	}
	if path == "" {
		path = runtime.Home
	}
	if path == "" {
		return ""
	}
	volume, err := diskspace.Of(filepath.Clean(path))
	if err != nil {
		fmt.Fprintf(loggedWarn(runtime.Warn), "statusline: disk space of %s: %v\n", path, err)
		return ""
	}
	if !volume.Low() {
		return ""
	}
	return red + "⚠ disk " + diskspace.GB(volume.Free) + " free" + reset
}
