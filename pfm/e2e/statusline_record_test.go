//go:build e2e

package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// e2eStatuslineRecord is what the status-line daemon was started from: the
// digest of its service definition.
const e2eStatuslineRecord = e2eManagedRoot + "/statusline-service.sha256"

// normalizeStatuslineRecord spells a record's digest the same for every home:
// the definition holds the home's path and mark. Only a digest of what is on
// disk in home is replaced, so a record of another definition stays a difference.
func normalizeStatuslineRecord(record, home string) (string, error) {
	digest := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	for _, path := range []string{
		filepath.Join(paths.LaunchAgentsDir(home), source.LaunchdLabel+".plist"),
		filepath.Join(home, ".config", "systemd", "user", source.SystemdUnit),
	} {
		definition, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("read the definition behind %s: %w", e2eStatuslineRecord, err)
		}
		if digest(string(definition)) == record {
			return digest(normalizeHome(string(definition), home)), nil
		}
	}
	return record, nil
}
