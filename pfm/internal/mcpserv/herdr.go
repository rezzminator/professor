package mcpserv

import (
	"fmt"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

func (current *backend) rowSocketPath(row ChatRow) (string, error) {
	if row.Backend == spawn.BackendHerdr {
		if !filepath.IsAbs(row.Socket) {
			return "", fmt.Errorf("native Herdr socket is not absolute: %q", row.Socket)
		}
		return row.Socket, nil
	}
	return current.paths.SocketUnder(row.Socket)
}

// projectedName is a projected row's name: a listing (inspect) shows a nameless
// chat by its stand-in; a caller matched on its row never signs with one.
func projectedName(row *compose.Row, inspect bool) string {
	if inspect {
		return row.ListedName()
	}
	return row.Name
}
