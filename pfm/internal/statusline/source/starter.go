package source

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/filelock"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// startGap spaces the detached starts of one machine user: a daemon that dies
// at birth is started this often, however many chats ask.
const startGap = 10 * time.Second

// retryGap spaces the retries of a spawn that failed, which started no daemon:
// the next caller tries again without waiting startGap, and the asks of one
// render spawn once.
const retryGap = time.Second

// Managed reports whether kind's service manager runs the daemon for home: its
// agent or unit is installed and, for systemd, runtimeDir (XDG_RUNTIME_DIR)
// holds a running user manager. A file that cannot be read counts as absent,
// and a render then starts the daemon itself.
func Managed(kind servicemanager.Kind, home, runtimeDir string) bool {
	needed := []string{
		filepath.Join(paths.SystemdUserDir(home), SystemdUnit),
		filepath.Join(runtimeDir, "systemd", "private"),
	}
	if kind == servicemanager.KindLaunchd {
		needed = []string{filepath.Join(paths.LaunchAgentsDir(home), LaunchdLabel+".plist")}
	}
	for _, path := range needed {
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return true
}

// Starter starts the daemon detached where no service manages it.
type Starter struct {
	Socket  string
	Managed func() bool
	// Spawn starts `pfm internal statusline-source --detached`.
	Spawn func() error
	Clock clock.Clock
}

// Start spawns one daemon, unless a service manages it, another process is
// starting one now, one was started under startGap ago, or a spawn failed under
// retryGap ago. It never waits.
func (starter Starter) Start() (returnErr error) {
	if starter.Managed() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(starter.Socket), 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	stamp, held, err := filelock.Take("start lock", starter.Socket+".start")
	if err != nil || !held {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, stamp.Close()) }()
	body, err := io.ReadAll(io.LimitReader(stamp, 64))
	if err != nil {
		return fmt.Errorf("read start stamp %s: %w", stamp.Name(), err)
	}
	now := starter.Clock.Now()
	// An empty or unreadable stamp is no earlier start; one ahead of the clock never holds.
	if last, err := strconv.ParseInt(strings.TrimSpace(string(body)), 10, 64); err == nil {
		if since := now.Sub(time.Unix(0, last)); since >= 0 && since < startGap {
			return nil
		}
	}
	if err := writeStartStamp(stamp, now); err != nil {
		return err
	}
	if err := starter.Spawn(); err != nil {
		// Dated back, so the stamp holds only retryGap from now.
		return errors.Join(err, writeStartStamp(stamp, now.Add(retryGap-startGap)))
	}
	return nil
}

// writeStartStamp records started in the held start stamp.
func writeStartStamp(stamp *os.File, started time.Time) error {
	if err := stamp.Truncate(0); err != nil {
		return fmt.Errorf("clear start stamp %s: %w", stamp.Name(), err)
	}
	if _, err := stamp.WriteAt([]byte(strconv.FormatInt(started.UnixNano(), 10)), 0); err != nil {
		return fmt.Errorf("write start stamp %s: %w", stamp.Name(), err)
	}
	return nil
}
