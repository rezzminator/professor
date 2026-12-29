package installer

import (
	"bytes"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestVSCodeExtensionLedgerRoundTripsSortedAndValidates pins writeVSCodeOwnership/readVSCodeOwnership directly.
func TestVSCodeExtensionLedgerRoundTripsSortedAndValidates(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	managed := filepath.Join(home, ".local", "share", "pfm", "install")
	path := filepath.Join(managed, vscodeOwnershipName)
	installer := &engine{
		options:     Options{Home: home, Stdout: &bytes.Buffer{}},
		apply:       true,
		managedRoot: managed,
		stamp:       "fixture",
	}

	unsorted := []string{
		filepath.Join(home, "z-product", "extensions", "professor"),
		filepath.Join(home, "a-product", "extensions", "professor"),
	}
	must(t, installer.writeVSCodeOwnership(path, nil, map[string]vscodeOwnershipRecord{}, unsorted, nil))
	_, extensions, _, _, err := readVSCodeOwnership(path)
	must(t, err)
	want := append([]string(nil), unsorted...)
	sort.Strings(want)
	if !reflect.DeepEqual(extensions, want) {
		t.Fatalf("round-tripped extensions = %v, want sorted %v", extensions, want)
	}

	relativeDoc := `{"version":1,"extensions":["relative/extensions/professor"]}`
	writeFixture(t, path, relativeDoc)
	if _, _, _, _, err := readVSCodeOwnership(
		path,
	); err == nil ||
		!strings.Contains(err.Error(), "invalid extension link path") {
		t.Fatalf("a relative extension path was accepted: err=%v", err)
	}

	duplicateTarget := filepath.Join(home, "dup", "extensions", "professor")
	duplicateDoc := fmt.Sprintf(`{"version":1,"extensions":[%q,%q]}`, duplicateTarget, duplicateTarget)
	writeFixture(t, path, duplicateDoc)
	if _, _, _, _, err := readVSCodeOwnership(
		path,
	); err == nil ||
		!strings.Contains(err.Error(), "duplicate extension link") {
		t.Fatalf("a duplicate extension path was accepted: err=%v", err)
	}
}
