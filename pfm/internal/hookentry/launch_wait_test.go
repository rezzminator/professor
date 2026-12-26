package hookentry

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLaunchStatusRejectsMissingAndInvalidFiles(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "status")
	_, missing := readLaunchStatus(path)
	if err := os.WriteFile(path, []byte("not-a-status\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, invalid := readLaunchStatus(path)
	if got, want := strings.ReplaceAll(
		fmt.Sprint(missing, " | ", invalid),
		path,
		"{status}",
	), "launcher status file missing: open {status}: no such file or directory | launcher status file invalid: parse=strconv.Atoi: parsing \"not-a-status\": invalid syntax value=\"not-a-status\""; got != want {
		t.Errorf("missing | invalid = %q, want %q", got, want)
	}
}
