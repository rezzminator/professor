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
	"testing"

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

// Two homes with the same install differ in their definition's text and may
// run different builds; a record that does not name its own home's files is a
// difference the snapshot must still show.
func TestSnapshotComparesStatuslineRecordsAcrossHomes(t *testing.T) {
	t.Parallel()
	digest := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return hex.EncodeToString(sum[:])
	}
	record := func(t *testing.T, build string, recorded func(definition string) string) string {
		t.Helper()
		home := t.TempDir()
		definition := "<string>" + home + "/Library/Logs/pfm/statusline.log</string>\n"
		for path, body := range map[string]string{
			filepath.Join(paths.LaunchAgentsDir(home), source.LaunchdLabel+".plist"): definition,
			filepath.Join(home, e2eCanonicalPFM):                                     build,
			filepath.Join(home, e2eStatuslineRecord):                                 recorded(definition),
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		snapshot, err := (&e2eHarness{t: t}).snapshot(home)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot[e2eStatuslineRecord]
	}
	own := func(build string) func(string) string {
		return func(definition string) string { return digest(definition) + " " + digest(build) }
	}
	want := record(t, "build one", own("build one"))
	if want == "" {
		t.Fatalf("the snapshot holds no %s", e2eStatuslineRecord)
	}
	for _, test := range []struct {
		name     string
		recorded func(string) string
		same     bool
	}{
		{"another home and build", own("build two"), true},
		{"a definition not on disk", func(string) string { return digest("older") + " " + digest("build two") }, false},
		{"a build not installed", own("build one"), false},
		{"an empty record", func(string) string { return "" }, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := record(t, "build two", test.recorded); (got == want) != test.same {
				t.Fatalf("record snapshot = %q against %q, want same=%v", got, want, test.same)
			}
		})
	}
}
