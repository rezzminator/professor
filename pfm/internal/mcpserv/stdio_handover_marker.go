package mcpserv

import (
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/rezzminator/professor/pfm/internal/stale"
)

// movableMarker is the compatible-proxy marker a stdio server serving in
// process holds while an install can still move it: its next client frame runs
// on the installed pfm, so doctor and an install's sweep must not read its
// replaced image as left behind. A failed hand-over drops the marker until a
// later one succeeds: that server does stay on the old image. (A server
// forwarding to the daemon holds the marker itself, runStdioTransport.)
type movableMarker struct {
	mutex   sync.Mutex
	home    string
	serving bool // in process, so this marker speaks for the server
	stuck   bool // the last hand-over failed
	file    *os.File
}

// update applies change, then holds or drops the marker to match. A marker
// that cannot be held costs the chat nothing but doctor's word, so it is a
// warning, never the server's end.
func (marker *movableMarker) update(warnings io.Writer, change func()) {
	marker.mutex.Lock()
	defer marker.mutex.Unlock()
	change()
	var err error
	switch held := marker.file != nil; {
	case marker.serving && !marker.stuck && !held:
		marker.file, err = stale.HoldCompatibleProxy(marker.home)
	case held && (!marker.serving || marker.stuck):
		err = marker.file.Close()
		marker.file = nil
	}
	if err != nil {
		fmt.Fprintf(warnings, "pfm mcp stdio: mark this server as one an install moves: %v\n", err)
	}
}

// holdWhileMovable marks this in-process server until release when an install
// moves it: through its own hand-over, or through the server that started it.
func (options StdioOptions) holdWhileMovable(warnings io.Writer) (release func()) {
	marker := &movableMarker{}
	switch {
	case options.moving != nil:
		marker = &options.moving.marker
	case !options.HandedOver:
		return func() {}
	}
	marker.update(warnings, func() { marker.home, marker.serving = options.Home, true })
	return func() { marker.update(warnings, func() { marker.serving = false }) }
}
