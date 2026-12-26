package run

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// engineBinary is a path the engine binary resolves to and nothing ever runs:
// Resolve needs an executable file, and the engine child starts through a fake
// Request.Runner.
func engineBinary(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "engine")
	if err := testjail.WriteExecutableNeverRun(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatalf("write engine binary %s: %v", path, err)
	}
	return path
}

// fakeEngine is the Request.Runner of a test: the engine child it starts
// plays output and starts nowhere.
func fakeEngine(output deps.StartOutput) *deps.FakeRunner {
	runner := &deps.FakeRunner{}
	runner.ScriptStartOutput(nil, output)
	return runner
}

// onlyStart is the one child a run started.
func onlyStart(t *testing.T, runner *deps.FakeRunner) deps.StartCall {
	t.Helper()
	starts := runner.Starts()
	if len(starts) != 1 {
		t.Fatalf("engine starts = %d (%v), want exactly 1", len(starts), starts)
	}
	return starts[0]
}

func headlessJail(t *testing.T) {
	t.Helper()
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	t.Setenv("PFM_SID_DIR", t.TempDir())
	t.Setenv("PFM_HOME", t.TempDir())
}

func fixtureDirs(dirs ...string) {
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			panic(err)
		}
	}
}

func claudeMachine(binary, configDir string) pfmconfig.Config {
	fixtureDirs(configDir)
	return pfmconfig.Config{
		Claude: pfmconfig.ClaudePrefs{Binary: binary}, Accounts: []pfmconfig.Account{{ID: 1, ConfigDir: configDir}},
	}
}

func codexMachine(binary, home string) pfmconfig.Config {
	fixtureDirs(home)
	login := []byte(`{"tokens":{"access_token":"fixture","account_id":"fixture"}}`)
	if err := os.WriteFile(filepath.Join(home, "auth.json"), login, 0o600); err != nil {
		panic(err)
	}
	return pfmconfig.Config{
		Codex: pfmconfig.CodexPrefs{Binary: binary}, CodexAccounts: []pfmconfig.CodexAccount{{ID: 1, Home: home}},
	}
}

// machineFor is a one-account machine of the Claude or Codex engine.
func machineFor(t *testing.T, engine pfmengine.ID) pfmconfig.Config {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "home")
	if engine == pfmengine.Codex {
		return codexMachine(engineBinary(t), dir)
	}
	return claudeMachine(engineBinary(t), dir)
}

// codexAnswer is the event stream of a Codex run that answers text and completes.
func codexAnswer(text string) string {
	return `{"type":"item.completed","item":{"type":"agent_message","text":` + strconv.Quote(text) + `}}` + "\n" +
		`{"type":"turn.completed"}` + "\n"
}

func mustRun(t *testing.T, request Request) Result {
	t.Helper()
	result, err := Run(context.Background(), request)
	if err != nil {
		t.Fatalf("Run(%q) error = %v", request.Prompt, err)
	}
	return result
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %#v, want %#v", what, got, want)
	}
}

// errText is err's message, "" for none.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// hostEnv is the parent environment plus the entries a test sets.
func hostEnv(values ...string) []string {
	return append(append([]string(nil), os.Environ()...), values...)
}

func testEnv(captureDir string, values ...string) []string {
	return append(hostEnv("CAPTURE_DIR="+captureDir), values...)
}

func envHas(environment []string, name string) bool {
	for _, entry := range environment {
		if key, _, found := strings.Cut(entry, "="); found && key == name {
			return true
		}
	}
	return false
}

func lastEnvironmentValue(environment []string, name string) string {
	value := ""
	for _, entry := range environment {
		if key, rest, found := strings.Cut(entry, "="); found && key == name {
			value = rest
		}
	}
	return value
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	must(t, err)
	return body
}

// captured is the trimmed text a child wrote to path.
func captured(t *testing.T, path string) string {
	t.Helper()
	return strings.TrimSpace(string(mustRead(t, path)))
}

func capturedLines(t *testing.T, path string) []string {
	t.Helper()
	body := bytes.TrimSuffix(mustRead(t, path), []byte("\n"))
	if len(body) == 0 {
		return nil
	}
	return strings.Split(string(body), "\n")
}

func containsPair(args []string, key, value string) bool {
	for index := 0; index+1 < len(args); index++ {
		if args[index] == key && args[index+1] == value {
			return true
		}
	}
	return false
}

func stringPtr(value string) *string { return &value }

// insideTempBase reports whether a captured working directory lies under base.
// The child reports its cwd PHYSICALLY (macOS /var is a symlink to /private/var), and the scratch dir
// is already gone by now, so it is base that gets resolved through the same symlinks.
func insideTempBase(t *testing.T, pwd, base string) bool {
	t.Helper()
	candidates := []string{filepath.Clean(base)}
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		candidates = append(candidates, filepath.Clean(resolved))
	}
	cleaned := filepath.Clean(pwd)
	for _, candidate := range candidates {
		if strings.HasPrefix(cleaned, candidate+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}
