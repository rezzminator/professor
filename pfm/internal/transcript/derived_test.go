package transcript

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFileClearedFrom: a /clear successor's derived-from record names the
// session it was cleared from; a session begot another way, a transcript
// without the record and a torn record name none, and a missing file is an
// error, never "none".
func TestFileClearedFrom(t *testing.T) {
	const cleared = "b4431d75-7834-4afa-b42b-218031bbf11a"
	derived := func(via string) string {
		return `{"type":"derived-from","v":1,"sessionId":"74fdc876-b1d6-45d7-b40a-d53b0bd67d60",` +
			`"sessions":[{"type":"claude_code_session","id":"` + cleared + `","via":"` + via + `"}]}`
	}
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{name: "cleared names its predecessor", lines: []string{`{"type":"mode","mode":"normal"}`, derived("clear")}, want: cleared},
		{name: "a fork names none", lines: []string{derived("fork")}},
		{name: "no record names none", lines: []string{`{"type":"mode","mode":"normal"}`}},
		{name: "a torn record names none", lines: []string{`{"type":"derived-from","sessions":[`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "successor.jsonl")
			writeHistory(t, path, tc.lines...)
			got, err := FileClearedFrom(path)
			if err != nil || got != tc.want {
				t.Fatalf("FileClearedFrom(%s) = %q, %v; want %q", path, got, err, tc.want)
			}
		})
	}
	missing := filepath.Join(t.TempDir(), "missing.jsonl")
	var open *OpenError
	if got, err := FileClearedFrom(missing); !errors.As(err, &open) || got != "" {
		t.Fatalf("FileClearedFrom(%s) = %q, %v; want an open error", missing, got, err)
	}
}

func writeHistory(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}
