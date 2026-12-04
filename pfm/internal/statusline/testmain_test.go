package statusline

import (
	"os"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/diskspace"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) {
	// Every render sees a roomy volume, never the machine's real free space.
	diskspace.Of = func(string) (diskspace.Volume, error) {
		return diskspace.Volume{Free: 10 * diskspace.Floor, Total: 20 * diskspace.Floor}, nil
	}
	os.Exit(testjail.Run(m))
}
