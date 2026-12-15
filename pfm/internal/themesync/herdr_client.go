package themesync

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	herdrSessionsDir = "sessions"
	herdrClientLog   = "herdr-client.log"
	// herdrClientTail bounds how much of a client log is read for its last start.
	herdrClientTail = 256 << 10
	// herdrClientHandshake is the client log's line once it is attached to its server (Herdr 0.9.5).
	herdrClientHandshake = "endpoint handshake succeeded"
)

// herdrClientLogs are the client logs of the named sessions, each beside its
// session's socket: a client start appends to one.
func herdrClientLogs(home string, sessions []string) ([]string, error) {
	socket, err := herdrDefaultSocket(home)
	if err != nil {
		return nil, err
	}
	var logs []string
	for _, name := range sessions {
		logs = append(logs, filepath.Join(filepath.Dir(socket), herdrSessionsDir, name, herdrClientLog))
	}
	return logs, nil
}

// herdrClientStart is a session client's identity, the last start line in its
// log's tail (event="app.startup"): "" while the log is absent or holds none.
// attached says a handshake with its server followed that start: a client
// still connecting when its server reloads may miss the reread.
func herdrClientStart(log string) (start string, attached bool, err error) {
	file, err := os.Open(log)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("themesync: open the Herdr client log %s: %w", log, err)
	}
	defer func() { _ = file.Close() }() // read-only
	info, err := file.Stat()
	if err != nil {
		return "", false, fmt.Errorf("themesync: stat the Herdr client log %s: %w", log, err)
	}
	if _, err := file.Seek(max(0, info.Size()-herdrClientTail), io.SeekStart); err != nil {
		return "", false, fmt.Errorf("themesync: seek the Herdr client log %s: %w", log, err)
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", false, fmt.Errorf("themesync: read the Herdr client log %s: %w", log, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		switch {
		case strings.Contains(line, `event="app.startup"`):
			start, attached = line, false
		case strings.Contains(line, herdrClientHandshake):
			attached = true
		}
	}
	return start, attached, nil
}
