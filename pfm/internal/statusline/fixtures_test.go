package statusline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// writeFile writes a fixture file, making its directory.
func writeFile(t testing.TB, path, body string) string {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

// writeLines writes a JSONL fixture: each line ends in a newline.
func writeLines(t testing.TB, path string, lines ...string) string {
	t.Helper()
	return writeFile(t, path, strings.Join(lines, "\n")+"\n")
}

func readJSON(t testing.TB, path string, into any) {
	t.Helper()
	body, err := os.ReadFile(path)
	must(t, err)
	must(t, json.Unmarshal(body, into))
}

// jailRuntime is a 120-column render whose every directory lies under root.
func jailRuntime(root string) Runtime {
	return Runtime{
		Home: root, CacheDir: filepath.Join(root, "cache"), RateLimitDir: filepath.Join(root, "rates"),
		SIDDir: filepath.Join(root, "sid"), TmuxDir: filepath.Join(root, "tmux"),
		ProcRoot: filepath.Join(root, "proc"), Columns: 120, UID: 1000, Env: map[string]string{},
	}
}

// screen renders payload and returns what the pane shows, ANSI stripped.
func screen(t testing.TB, runtime Runtime, payload string) string {
	t.Helper()
	got, err := Render(context.Background(), []byte(payload), runtime)
	must(t, err)
	return stripANSICodes(got)
}

func wantText(t testing.TB, label, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %q, want %q", label, got, want)
	}
}
