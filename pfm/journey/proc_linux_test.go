//go:build journey

package journey

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/journey/harness"
)

// processCwd is process pid's working directory, "" when it is gone since the listing.
func processCwd(c *harness.Ctx, pid int) string {
	cwd, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/cwd")
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		c.Failf("read process %d's working directory: %v", pid, err)
	}
	return strings.TrimSuffix(cwd, " (deleted)")
}

// imageInodes is the inode of the file process pid's executable was started from, replaced since or not;
// none when it is gone.
func imageInodes(c *harness.Ctx, pid string) []string {
	return strings.Fields(c.Read("stat", "-L", "-c", "%i", "/proc/"+pid+"/exe").Stdout)
}
