//go:build jail

package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func writeEngineStub(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "engine")
	script := "#!/bin/sh\nset -eu\n" + body + "\n"
	if err := testjail.WriteExecutable(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitForProcessExit(t *testing.T, pid int) {
	t.Helper()
	testwait.Until(t, fmt.Sprintf("descendant process %d to exit after cancellation", pid), func() (bool, string) {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return true, ""
		} else if err != nil {
			t.Fatalf("probe descendant process %d: %v", pid, err)
		}
		state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return false, fmt.Sprintf("ps: %v", err)
		}
		lastState := strings.TrimSpace(string(state))
		return strings.HasPrefix(lastState, "Z"), "state " + lastState
	})
}

func TestRunNativeStreamsStdinAndPreservesUnknownArgs(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	userSchema := filepath.Join(capture, "user-schema.json")
	must(t, os.WriteFile(userSchema, []byte(`{"type":"object"}`), 0o600))
	binary := writeEngineStub(t, `cat > "$CAPTURE_DIR/stdin"
printf '%s\n' "$@" > "$CAPTURE_DIR/args"
printf 'first\n'
read -r _ < "$CAPTURE_DIR/release"
printf 'second\n'`)
	release := filepath.Join(capture, "release")
	must(t, syscall.Mkfifo(release, 0o600))
	writer := &observedWriter{first: make(chan struct{})}
	request := Request{
		Config: claudeMachine(binary, filepath.Join(t.TempDir(), "cc")), Engine: pfmengine.Claude,
		Prompt: "unused", Native: true, Env: testEnv(capture), Stdin: strings.NewReader("streamed input\n"),
		Stdout: writer, Args: []string{"--future-flag", "value with spaces", "--output-schema", userSchema},
	}
	done := make(chan struct{})
	var result Result
	var runErr error
	go func() {
		result, runErr = Run(context.Background(), request)
		close(done)
	}()
	testwait.Receive(t, "native output to stream before process completion", writer.first)
	select {
	case <-done:
		t.Fatal("native runner completed before the delayed output was written")
	default:
	}
	if err := os.WriteFile(release, []byte("go\n"), 0o600); err != nil {
		t.Fatalf("release the engine stub: %v", err)
	}
	testwait.Receive(t, "the native runner to complete once the stub was released", done)
	must(t, runErr)
	equal(t, "streamed output", writer.String(), "first\nsecond\n")
	equal(t, "stdin", string(mustRead(t, filepath.Join(capture, "stdin"))), "streamed input\n")
	args := capturedLines(t, filepath.Join(capture, "args"))
	if !containsPair(args, "--future-flag", "value with spaces") {
		t.Fatalf("unknown native args were not preserved: %#v", args)
	}
	if !containsPair(args, "--output-schema", userSchema) {
		t.Fatalf("native user schema arg was not preserved: %#v", args)
	}
	if _, err := os.Stat(userSchema); err != nil {
		t.Fatalf("native user schema was removed: %v", err)
	}
	equal(t, "native answer", result.Answer, "first\nsecond\n")
}

// waitForFile waits for path to exist AND be non-empty. Existence alone is
// not enough: the shell redirection that creates it (`echo "$!" > path`)
// opens/truncates the file before the write lands, so a poll that only
// checks os.Stat can observe the file mid-creation, empty, and hand the
// caller zero bytes to parse.
func waitForFile(t *testing.T, path string) {
	t.Helper()
	testwait.Until(t, "file "+path+" to appear with content", func() (bool, string) {
		info, err := os.Stat(path)
		if err != nil {
			return false, err.Error()
		}
		return info.Size() > 0, "empty file"
	})
}

// killsProcessGroup runs request until its child recorded a descendant's pid, fires the deadline
// and waits for the run to report the timeout and the descendant to be gone.
func killsProcessGroup(t *testing.T, request Request, pidPath string) {
	t.Helper()
	ctx := newArmedDeadlineContext()
	done := make(chan struct{})
	var result Result
	var err error
	go func() {
		result, err = Run(ctx, request)
		close(done)
	}()
	waitForFile(t, pidPath)
	ctx.arm()
	testwait.Receive(t, "Run() to return after the deadline was armed", done)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) || !result.TimedOut {
		t.Fatalf("timeout err/result = %v/%#v", err, result)
	}
	var pid int
	if _, scanErr := fmt.Sscanf(captured(t, pidPath), "%d", &pid); scanErr != nil {
		t.Fatalf("child pid: %v", scanErr)
	}
	waitForProcessExit(t, pid)
}

func TestRunTimeoutKillsProcessGroup(t *testing.T) {
	headlessJail(t)
	capture := t.TempDir()
	binary := writeEngineStub(t, `(`+testwait.Hold+` >/dev/null) &
echo "$!" > "$CAPTURE_DIR/child-pid"
`+testwait.Hold)
	killsProcessGroup(t, Request{
		Config: claudeMachine(binary, filepath.Join(t.TempDir(), "cc")), Engine: pfmengine.Claude, Prompt: "hello",
		Env: testEnv(capture),
	}, filepath.Join(capture, "child-pid"))
}
