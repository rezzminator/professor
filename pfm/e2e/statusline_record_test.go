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
	"strings"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// e2eStatuslineRecord is what the status-line daemon was started from: the
// digests of its service definition and of the installed pfm.
const e2eStatuslineRecord = e2eManagedRoot + "/statusline-service.sha256"

// normalizeStatuslineRecord spells a record's digests the same for every home:
// the definition holds the home's path and mark, and each home may run its own
// build. Only a digest of what is on disk in home is replaced, so a record that
// names another definition or build stays a difference.
func normalizeStatuslineRecord(record, home string) (string, error) {
	digest := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	definitionDigest, binaryDigest, _ := strings.Cut(record, " ")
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
		if digest(string(definition)) == definitionDigest {
			definitionDigest = digest(normalizeHome(string(definition), home))
			break
		}
	}
	binary, err := os.ReadFile(filepath.Join(home, e2eCanonicalPFM))
	if err != nil {
		return "", fmt.Errorf("read the pfm behind %s: %w", e2eStatuslineRecord, err)
	}
	if digest(string(binary)) == binaryDigest {
		binaryDigest = "<E2E_INSTALLED_PFM>"
	}
	return definitionDigest + " " + binaryDigest, nil
}
