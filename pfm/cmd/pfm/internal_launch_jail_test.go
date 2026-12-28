//go:build jail

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// Jail: the subject is the launcher exec-ing a real child (a re-executed test binary runs it).
func TestInternalLaunchPrintExecsDirectlyWithoutTmux(t *testing.T) {
	root := jailTest(t)
	realBinary := filepath.Join(root, "bin", "claude")
	writeExecutable(t, realBinary, "#!/bin/sh\nprintf 'direct:%s\\n' \"$*\"\nexit 7\n")
	command := exec.Command(os.Args[0], "-test.run=^TestInternalLaunchPrintHelper$")
	command.Env = append(os.Environ(),
		"PFM_TEST_LAUNCH_PRINT_HELPER=1",
		"PFM_TEST_LAUNCH_REAL="+realBinary,
	)
	output, err := command.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("print helper error=%v output=%q, want status 7", err, output)
	}
	if got, want := string(output), "direct:-p hello\n"; got != want {
		t.Fatalf("direct output=%q, want %q", got, want)
	}
	entries, err := os.ReadDir(os.Getenv("PFM_TMUX_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("print launch created tmux entries: %v", entries)
	}
}

func TestInternalLaunchPrintHelper(t *testing.T) {
	if os.Getenv("PFM_TEST_LAUNCH_PRINT_HELPER") != "1" {
		t.Skip("internal launch print fixture runs only as a helper process")
	}
	code := run(
		[]string{"internal", "launch", "--real", os.Getenv("PFM_TEST_LAUNCH_REAL"), "--", "-p", "hello"},
		os.Stdout,
		os.Stderr,
	)
	os.Exit(code)
}

func writeExecutable(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutable(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

type synchronizedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (buffer *synchronizedBuffer) Write(content []byte) (int, error) {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.b.Write(content)
}

func (buffer *synchronizedBuffer) String() string {
	buffer.mu.Lock()
	defer buffer.mu.Unlock()
	return buffer.b.String()
}

func TestDoctorReportsClaudeLauncherMissingDisplacedAndOK(t *testing.T) {
	root := jailTest(t)
	home := filepath.Join(root, "home")
	testjail.PinClaudeAsk(t, home)
	stageCrosschatWiring(t)
	canonical := filepath.Join(home, ".local", "bin", "claude")
	managed := filepath.Join(home, ".local", "share", "pfm", "install", "bin", "claude")
	native := filepath.Join(home, ".local", "share", "claude", "versions", "fixture")
	if err := os.Remove(canonical); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(managed); err != nil {
		t.Fatal(err)
	}

	doctor := func() (int, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := run([]string{"doctor"}, &stdout, &stderr)
		if stderr.Len() != 0 {
			t.Fatalf("doctor stderr=%q", stderr.String())
		}
		return code, stdout.String()
	}
	code, output := doctor()
	if code != 3 || !strings.Contains(output, "doctor: launcher: missing — run pfm install") {
		t.Fatalf("missing launcher doctor code=%d:\n%s", code, output)
	}

	stubExecutable(t, managed)
	if err := os.Symlink(managed, canonical); err != nil {
		t.Fatal(err)
	}
	code, output = doctor()
	if code != 0 || !strings.Contains(output, "doctor: launcher: ok") {
		t.Fatalf("healthy launcher doctor code=%d:\n%s", code, output)
	}

	if err := os.Remove(canonical); err != nil {
		t.Fatal(err)
	}
	stubExecutable(t, native)
	if err := os.Symlink(native, canonical); err != nil {
		t.Fatal(err)
	}
	code, output = doctor()
	if code != 3 || !strings.Contains(output, "doctor: launcher: DISPLACED by "+native+" — run pfm install") {
		t.Fatalf("displaced launcher doctor code=%d:\n%s", code, output)
	}
}

// stubExecutable writes an executable file the code under test only inspects;
// nothing in the test starts it.
func stubExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}
