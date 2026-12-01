//go:build jail

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestInternalLaunchNoTTYCreatesListedSessionAndPropagatesExit(t *testing.T) {
	testjail.TmuxServer(t)
	root := jailTest(t)
	// The test calls run from a goroutine, so inheriting a managed parent
	// socket would take the pass-through branch and syscall.Exec the fixture
	// over the entire Go test process. Keep this launch outside tmux so the
	// bounded readiness wait below remains alive to report fixture failures.
	t.Setenv("TMUX", "")
	t.Setenv("PFM_LAUNCH_PASSTHROUGH", "")
	socket := "cc-1700000000-123-456"
	tmuxDir := filepath.Join(root, "tmux-"+fmt.Sprint(os.Getuid()))
	if err := os.MkdirAll(tmuxDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PFM_TMUX_DIR", tmuxDir)
	t.Setenv("PFM_TEST_FRESH_SOCKET", socket)
	t.Setenv(paths.EnvProcRoot, paths.SystemProcRoot())
	t.Setenv("CLAUDE_CODE_SESSION_ID", "poison-parent")
	t.Setenv("CLAUDECODE", "poison-parent")
	t.Setenv("CLAUDE_CODE_CHILD_SESSION", "poison-parent")
	t.Setenv("ANTHROPIC_BASE_URL", "https://poison.invalid")
	if err := os.MkdirAll(filepath.Join(root, "caller-config"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(root, "caller-config"))

	ready := filepath.Join(root, "ready")
	// The fixture blocks reading this FIFO until the test releases it; the test holds
	// it open read-write, so a release written before the fixture opens it still waits there.
	release := filepath.Join(root, "release")
	if err := syscall.Mkfifo(release, 0o600); err != nil {
		t.Fatal(err)
	}
	releaseFIFO, err := os.OpenFile(release, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = releaseFIFO.Close() })
	evidence := filepath.Join(root, "evidence")
	transcript := filepath.Join(root, "claude", "project", "11111111-1111-4111-8111-111111111111.jsonl")
	realBinary := filepath.Join(root, "bin", "claude")
	writeExecutable(t, realBinary, `#!/bin/sh
set -eu
/bin/bash -c '`+testwait.HoldAs("claude")+`' &
claude_child=$!
trap 'kill "$claude_child" 2>/dev/null || true; wait "$claude_child" 2>/dev/null || true' EXIT
socket=$(basename "${TMUX%%,*}")
mkdir -p "$(dirname "$CC_LAUNCH_TRANSCRIPT")" "$PFM_SID_DIR"
printf '%s\n' '{"type":"user","cwd":"/work","message":{"content":"fixture"}}' > "$CC_LAUNCH_TRANSCRIPT"
printf '%s' "$CC_LAUNCH_TRANSCRIPT" > "$PFM_SID_DIR/$socket"
{
  printf 'tmux=%s\n' "$socket"
  printf 'argv=%s\n' "$*"
  printf 'config=%s\n' "${CLAUDE_CONFIG_DIR-unset}"
  printf 'force=%s\n' "${FORCE_PROMPT_CACHING_5M-unset}"
  printf 'ttl=%s\n' "${CACHE_LIVE_CONTROL_MAIN_TTL-unset}"
  printf 'sid=%s\n' "${CLAUDE_CODE_SESSION_ID-unset}"
  printf 'child=%s\n' "${CLAUDE_CODE_CHILD_SESSION-unset}"
  printf 'endpoint=%s\n' "${ANTHROPIC_BASE_URL-unset}"
} > "$CC_LAUNCH_EVIDENCE"
: > "$CC_LAUNCH_READY"
read -r _ < "$CC_LAUNCH_RELEASE"
exit 3
`)
	t.Setenv("CC_LAUNCH_READY", ready)
	t.Setenv("CC_LAUNCH_RELEASE", release)
	t.Setenv("CC_LAUNCH_EVIDENCE", evidence)
	t.Setenv("CC_LAUNCH_TRANSCRIPT", transcript)

	var stdout, stderr synchronizedBuffer
	done := make(chan int, 1)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		done <- run([]string{"internal", "launch", "--real", realBinary, "--cwd", filepath.Join(root, "work"), "--", "--resume", "fixture-id", "--dangerously-skip-permissions"}, &stdout, &stderr)
	}()
	// A failed assertion must not strand the seven-day launcher wait or its
	// fixture process. The original test leaked both when ls or readiness
	// failed, which turned one failure into an 11-minute package hang.
	t.Cleanup(func() {
		select {
		case <-finished:
			return
		default:
		}
		_, _ = releaseFIFO.WriteString("cleanup\n")
		kill := exec.Command("tmux", "-S", filepath.Join(tmuxDir, socket), "kill-server")
		kill.Env = os.Environ()
		_ = kill.Run()
		testwait.Receive(t, "the launcher to return after cleanup", finished)
	})
	waitForPath(t, ready)

	var listOut, listErr bytes.Buffer
	testwait.Until(t, "pfm ls --plain to observe the fake Claude as live", func() (bool, string) {
		listOut.Reset()
		listErr.Reset()
		if code := runWithTestTimeout(t, "pfm ls --plain", func() int {
			return run([]string{"ls", "--plain"}, &listOut, &listErr)
		}); code != 0 {
			t.Fatalf("pfm ls --plain code=%d stderr=%q", code, listErr.String())
		}
		return strings.Contains(listOut.String(), "● fixture"), listOut.String()
	})
	var tsvOut, tsvErr bytes.Buffer
	if code := runWithTestTimeout(t, "pfm ls --tsv", func() int {
		return run([]string{"ls", "--tsv"}, &tsvOut, &tsvErr)
	}); code != 0 {
		t.Fatalf("pfm ls --tsv code=%d stderr=%q", code, tsvErr.String())
	}
	if !strings.Contains(tsvOut.String(), "\t"+socket+"\n") {
		t.Fatalf("live TSV omitted launch socket %q:\n%s", socket, tsvOut.String())
	}
	if _, err := releaseFIFO.WriteString("release\n"); err != nil {
		t.Fatal(err)
	}
	if code, _ := testwait.Receive(t, "internal launch to return after its pane exited", done); code != 3 {
		t.Fatalf(
			"internal launch code=%d, want fake Claude status 3; stdout=%q stderr=%q",
			code,
			stdout.String(),
			stderr.String(),
		)
	}
	if got, want := stdout.String(), "pfm launch: "+socket+" "+socket+"\n"; got != want {
		t.Fatalf("stdout=%q, want one socket line %q", got, want)
	}
	if stderr.String() != "" {
		t.Fatalf("stderr=%q, want empty", stderr.String())
	}
	proof, err := os.ReadFile(evidence)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"tmux=" + socket,
		"argv=--remote-control --resume fixture-id --dangerously-skip-permissions --settings {",
		"ttl=1h",
		"config=" + filepath.Join(root, "caller-config"),
		"force=unset", "sid=unset", "child=unset", "endpoint=unset",
	} {
		if !strings.Contains(string(proof), want) {
			t.Fatalf("launch evidence missing %q:\n%s", want, proof)
		}
	}
	values, err := paths.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	launches, err := fleetdb.OpenLaunches(context.Background(), values)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := launches.Close(); err != nil {
			t.Error(err)
		}
	}()
	record, err := launches.LaunchFor(context.Background(), "fixture-id")
	if err != nil {
		t.Fatal(err)
	}
	if record.SessionID != "fixture-id" || record.Account != 1 || !record.Cache1H {
		t.Fatalf("managed launcher record=%+v", record)
	}
}

func waitForPath(t *testing.T, path string) {
	t.Helper()
	testwait.Until(t, "the fixture to create "+path, func() (bool, string) {
		_, err := os.Stat(path)
		if err != nil {
			return false, err.Error()
		}
		return true, ""
	})
}

func runWithTestTimeout(t *testing.T, name string, run func() int) int {
	t.Helper()
	result := make(chan int, 1)
	go func() { result <- run() }()
	code, _ := testwait.Receive(t, name+" to return", result)
	return code
}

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

// Jail: the subject is the tmux child the launcher starts, a fixture script found on PATH.
func TestInternalLaunchFreshAndExplicitRecordBeforeTmux(t *testing.T) {
	for _, scenario := range []struct {
		name, explicit string
		arguments      []string
	}{
		{name: "fresh"},
		{name: "explicit", explicit: "22222222-2222-4222-8222-222222222222", arguments: []string{"--session-id", "22222222-2222-4222-8222-222222222222"}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			root := jailTest(t)
			t.Setenv("TMUX", "")
			t.Setenv("PFM_LAUNCH_PASSTHROUGH", "")
			bin := filepath.Join(root, "bin")
			argumentsPath := filepath.Join(root, "tmux-arguments")
			writeExecutable(
				t,
				filepath.Join(bin, "tmux"),
				"#!/bin/sh\ncase \" $* \" in\n *' new-session '*) printf '%s\\n' \"$*\" > \"$CC_TMUX_ARGUMENTS\"; printf 'fixture tmux refused' >&2; exit 9;;\n *' display-message '*) echo \"$PPID\";;\n *' kill-server '*) exit 0;;\n esac\n",
			)
			realBinary := filepath.Join(bin, "claude")
			writeExecutable(t, realBinary, "#!/bin/sh\nexit 0\n")
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("CC_TMUX_ARGUMENTS", argumentsPath)
			var stdout, stderr bytes.Buffer
			arguments := append(
				[]string{"internal", "launch", "--real", realBinary, "--cwd", root, "--"},
				scenario.arguments...)
			if code := run(
				arguments,
				&stdout,
				&stderr,
			); code != 1 ||
				!strings.Contains(stderr.String(), "fixture tmux refused") {
				t.Fatalf("launcher code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
			}
			content, err := os.ReadFile(argumentsPath)
			if err != nil {
				t.Fatal(err)
			}
			line := string(content)
			matches := regexp.MustCompile(`'--session-id' '([^']+)'`).FindStringSubmatch(line)
			if len(matches) != 2 || strings.Count(line, "--session-id") != 1 {
				t.Fatalf("tmux command has no single session id: %q", line)
			}
			id := matches[1]
			if scenario.explicit != "" && id != scenario.explicit {
				t.Fatalf("session id=%q, want %q", id, scenario.explicit)
			}
			values, err := paths.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			launches, err := fleetdb.OpenLaunches(context.Background(), values)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := launches.Close(); err != nil {
					t.Error(err)
				}
			}()
			record, err := launches.LaunchFor(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if record.Account != 1 || !record.Cache1H || string(record.Engine) != "cc" {
				t.Fatalf("launcher record=%+v", record)
			}
		})
	}
}

// Jail: the subject is a real tmux child failing to start; a fixture script on PATH plays it.
func TestInternalLaunchTmuxStartFailureIsLoudAndNeverFallsBack(t *testing.T) {
	root := jailTest(t)
	bin := filepath.Join(root, "broken-bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "bare-claude-ran")
	writeExecutable(t, filepath.Join(bin, "tmux"), "#!/bin/sh\nprintf 'fixture tmux refused' >&2\nexit 9\n")
	realBinary := filepath.Join(bin, "claude")
	writeExecutable(t, realBinary, "#!/bin/sh\n: > \"$CC_BARE_MARKER\"\n")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CC_BARE_MARKER", marker)

	var stdout, stderr bytes.Buffer
	code := run([]string{"internal", "launch", "--real", realBinary, "--", "--resume", "fixture"}, &stdout, &stderr)
	if got, want := rooted(
		stderr.String(),
		root,
	), "pfm internal launch: create chat server: exit status 9: fixture tmux refused\nterminate unrecorded chat server: exit status 9: fixture tmux refused\n"; code != 1 ||
		got != want {
		t.Fatalf("tmux failure code=%d stdout=%q stderr = %q, want %q", code, stdout.String(), got, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("failed tmux start fell back to bare Claude: %v", err)
	}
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
