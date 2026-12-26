package action

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestGoldenCommandLines(t *testing.T) {
	home := t.TempDir()
	var actual strings.Builder
	fmt.Fprintln(&actual, "# A — an agent's open")
	for _, request := range stressRequests(home) {
		line, err := planAgent(request)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&actual, "A\ta=%d\th=%t\tline=%s\n", request.PrimaryAccount, request.Cache1H,
			strings.ReplaceAll(line, home, "/home/test"))
	}
	actionGolden(t, "cmdlines.txt", actual.String())
}

// actionGolden compares got with testdata/golden/{file}; a mismatch prints the
// actual as a GOLDEN line the regeneration reads.
func actionGolden(t *testing.T, file, got string) {
	t.Helper()
	want, err := os.ReadFile(filepath.Join(testjail.ModuleRoot(), "testdata", "golden", file))
	got = uuidPattern.ReplaceAllStringFunc(got, func(id string) string {
		if strings.Contains(string(want), id) {
			return id
		}
		return "{uuid}"
	})
	if err != nil || string(want) != got {
		t.Errorf("testdata/golden/%s: %v\nGOLDEN testdata/golden/%s = %q", file, err, file, got)
	}
}

// uuidPattern matches the fresh session ids a launch draws; a fixture's own id stands in the golden as it is.
var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// rooted writes the test's temp root as {root}, so output naming a t.TempDir() compares exactly.
func rooted(t *testing.T, s string) string {
	return strings.ReplaceAll(s, filepath.Dir(t.TempDir()), "{root}")
}
