package installer

// The one installer test harness and the one-line file calls every test of
// this package uses. Sibling helpers elsewhere: testConfigPath and emptyProcRoot
// (testmain_test.go), fakeRunner (scheduler_gate_test.go).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// installHost is one temporary host an install runs against: its home, the
// command runner and the output of the latest run.
type installHost struct {
	t      *testing.T
	Home   string
	Out    *bytes.Buffer
	Runner CommandRunner
}

func newInstallHost(t *testing.T) *installHost {
	t.Helper()
	return &installHost{t: t, Home: t.TempDir(), Out: &bytes.Buffer{}, Runner: &fakeRunner{}}
}

// path is a path under the host's home.
func (host *installHost) path(parts ...string) string {
	return filepath.Join(append([]string{host.Home}, parts...)...)
}

// options are the usual defaults; each mutate then sets what the test is about.
func (host *installHost) options(mode Mode, mutate ...func(*Options)) Options {
	host.t.Helper()
	options := Options{
		MCPConfigPath: testConfigPath(host.t),
		Mode:          mode,
		Home:          host.Home,
		Runner:        host.Runner,
		Stdout:        host.Out,
	}
	for _, change := range mutate {
		change(&options)
	}
	return options
}

// run empties Out, runs the installer and returns its report, output and error.
func (host *installHost) run(mode Mode, mutate ...func(*Options)) (Report, string, error) {
	host.t.Helper()
	host.Out.Reset()
	report, err := Run(context.Background(), host.options(mode, mutate...))
	return report, host.Out.String(), err
}

// mustRun is run for an install that has to succeed; it returns the output.
func (host *installHost) mustRun(mode Mode, mutate ...func(*Options)) string {
	host.t.Helper()
	_, output, err := host.run(mode, mutate...)
	if err != nil {
		host.t.Fatalf("install mode %d: %v\n%s", mode, err, output)
	}
	return output
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// writeFixture writes a 0600 file, making its parents.
func writeFixture(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(content), 0o600))
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	must(t, err)
	return string(content)
}

func writeJSONFile(t *testing.T, path string, document any) {
	t.Helper()
	raw, err := json.Marshal(document)
	must(t, err)
	writeFixture(t, path, string(raw))
}

func readJSONFile[T any](t *testing.T, path string) T {
	t.Helper()
	var document T
	if err := json.Unmarshal([]byte(readFixture(t, path)), &document); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return document
}

func makeDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		must(t, os.MkdirAll(dir, 0o700))
	}
}

// linkFixture makes link point at target, making link's parents.
func linkFixture(t *testing.T, target, link string) {
	t.Helper()
	makeDirs(t, filepath.Dir(link))
	must(t, os.Symlink(target, link))
}

// pathExists reports whether path itself is there (a dangling link is).
func pathExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("inspect %s: %v", path, err)
	}
	return err == nil
}

func wantPresent(t *testing.T, files ...string) {
	t.Helper()
	for _, path := range files {
		if !pathExists(t, path) {
			t.Errorf("%s is absent, want it present", path)
		}
	}
}

func wantGone(t *testing.T, files ...string) {
	t.Helper()
	for _, path := range files {
		if pathExists(t, path) {
			t.Errorf("%s is present, want it absent", path)
		}
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	if got := readFixture(t, path); got != want {
		t.Fatalf("%s = %q, want %q", path, got, want)
	}
}

func assertLink(t *testing.T, target, wanted string) {
	t.Helper()
	got, linked := resolvedLink(target)
	if !linked || got != wanted {
		t.Fatalf("link %s -> %q,%v, want %q,true", target, got, linked, wanted)
	}
}

func recordFixtureSourceRepo(t *testing.T, home, repo string) {
	t.Helper()
	must(t, paths.WriteSourceRepoMarker(home, repo))
}

// outputLines are the lines of out holding any of the marks, in order.
func outputLines(out string, marks ...string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		for _, mark := range marks {
			if strings.Contains(line, mark) {
				lines = append(lines, line)
				break
			}
		}
	}
	return lines
}

func wantOutputLines(t *testing.T, out string, want []string, marks ...string) {
	t.Helper()
	if got := outputLines(out, marks...); !slices.Equal(got, want) {
		t.Fatalf("output lines holding %q:\n got %q\nwant %q\nwhole output:\n%s", marks, got, want, out)
	}
}
