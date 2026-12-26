package gather

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSessionFromCrumbPrefersThePaneOverItsSocket(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"cc-1-2-3.%1": "/p/pane-id.jsonl\n",
		"cc-1-2-3":    "/p/socket-id.jsonl",
		"cc-1-2-4":    "  \n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		socket, pane      string
		id, transcript    string
		exactID, exactErr string
	}{
		{"cc-1-2-3", "%1", "pane-id", "/p/pane-id.jsonl", "pane-id", ""},
		{"cc-1-2-3", "%2", "socket-id", "/p/socket-id.jsonl", "", ""},
		{"cc-1-2-4", "%1", "", "", "", ""},
		{"cc-9-9-9", "", "", "", "", "invalid pane breadcrumb name: socket \"cc-9-9-9\" pane \"\""},
	} {
		id, transcript, err := SessionFromCrumb(dir, row.socket, row.pane)
		if err != nil || id != row.id || transcript != row.transcript {
			t.Fatalf("SessionFromCrumb(%s, %s) = %q, %q, %v; want %q, %q",
				row.socket, row.pane, id, transcript, err, row.id, row.transcript)
		}
		exact, _, exactErr := SessionFromPaneCrumb(dir, row.socket, row.pane)
		got := ""
		if exactErr != nil {
			got = exactErr.Error()
		}
		if exact != row.exactID || got != row.exactErr || (got != "" && !errors.Is(exactErr, ErrInvalidPaneCrumb)) {
			t.Fatalf("SessionFromPaneCrumb(%s, %s) = %q, %v; want %q, %q",
				row.socket, row.pane, exact, exactErr, row.exactID, row.exactErr)
		}
	}
}
