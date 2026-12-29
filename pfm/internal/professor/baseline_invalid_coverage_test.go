package professor

import (
	"strings"
	"testing"
)

func TestLoadRejectsNamedCoverageRule(t *testing.T) {
	root := t.TempDir()
	path := BaselinePath(root)
	raw := []byte(
		`{"version":3,"files":{},"retiredAccepted":[{"path":"docs","name":"/old","coverage":true,"reason":"hand edited"}]}`,
	)
	writeFile(t, path, string(raw))
	if _, err := Load(
		root,
	); err == nil || !strings.Contains(err.Error(), "BASELINE-MALFORMED") ||
		!strings.Contains(err.Error(), "coverage") {
		t.Fatalf("unclosable named coverage rule loaded: %v", err)
	}
	if got := readFile(t, path); got != string(raw) {
		t.Fatalf("invalid baseline rewritten: %q", got)
	}
}
