package doctor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testjail/fakegit"
)

// scriptHooksPathRead scripts a repository at the working directory, then
// answers the core.hooksPath read with result and err.
func scriptHooksPathRead(t *testing.T, result deps.RunResult, err error) *deps.FakeRunner {
	t.Helper()
	cwd, wdErr := os.Getwd()
	if wdErr != nil {
		t.Fatal(wdErr)
	}
	runner := &deps.FakeRunner{}
	runner.Script(
		[]string{"git", "-C", cwd, "rev-parse"},
		deps.RunResult{Stdout: []byte(cwd + "\n")},
		nil,
	)
	runner.Script([]string{"git", "-C", cwd, "config"}, result, err)
	return runner
}

func TestDoctorPrePushNamesHooksPathReadExitAndStderr(t *testing.T) {
	runner := scriptHooksPathRead(t, deps.RunResult{
		Stderr:   []byte("error: key does not contain a section: core\n"),
		ExitCode: 2,
	}, nil)
	gate := inspectPrePushGateWithRunner(context.Background(), runner)
	if gate.State != unreadableState || gate.Error == nil {
		t.Fatalf("gate state=%q error=%v, want %q with an error", gate.State, gate.Error, unreadableState)
	}
	message := gate.Error.Error()
	for _, want := range []string{"exit 2", "key does not contain a section"} {
		if !strings.Contains(message, want) {
			t.Fatalf("gate error %q does not name %q", message, want)
		}
	}
	if strings.Contains(message, "<nil>") {
		t.Fatalf("gate error %q renders a nil error", message)
	}
}

func TestDoctorPrePushWrapsHooksPathRunError(t *testing.T) {
	runErr := errors.New("git killed by signal")
	runner := scriptHooksPathRead(t, deps.RunResult{ExitCode: -1}, runErr)
	gate := inspectPrePushGateWithRunner(context.Background(), runner)
	if gate.State != unreadableState {
		t.Fatalf("gate state=%q error=%v, want %q", gate.State, gate.Error, unreadableState)
	}
	if !errors.Is(gate.Error, runErr) {
		t.Fatalf("gate error %v does not wrap the Run error", gate.Error)
	}
}

func TestDoctorPrePushAcceptsEquivalentHooksPaths(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir(filepath.Join(root, ".githooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := testjail.WriteExecutableNeverRun(
		filepath.Join(root, ".githooks", "pre-push"),
		[]byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, state string }{
		{".githooks", "armed"}, {filepath.Join(root, ".githooks"), "armed"}, {"./child/../.githooks", "armed"}, {filepath.Join(root, "elsewhere"), "unwired"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			runner := scriptHooksPathRead(t, deps.RunResult{Stdout: []byte(tc.path + "\n")}, nil)
			gate := inspectPrePushGateWithRunner(context.Background(), runner)
			if gate.State != tc.state || gate.Error != nil {
				t.Fatalf("gate=%+v; want %s", gate, tc.state)
			}
		})
	}
}

func TestDoctorPluginPrePushRowsPerRepository(t *testing.T) {
	git := &fakegit.Runner{}
	home, clone := t.TempDir(), t.TempDir()
	if err := paths.WriteSourceRepoMarker(home, clone); err != nil {
		t.Fatal(err)
	}
	mk := func(name string) string {
		dir := filepath.Join(clone, "plugins", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		git.Must(t, dir, "init", "-q")
		return filepath.Join(dir, ".git", "hooks")
	}
	write := func(hooks, content string) {
		if err := os.MkdirAll(hooks, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := testjail.WriteExecutableNeverRun(
			filepath.Join(hooks, "pre-push"),
			[]byte(content),
			0o755,
		); err != nil {
			t.Fatal(err)
		}
	}
	armedHooks := mk("armed")
	write(armedHooks, string(installer.PluginPrePushHook(clone)))
	mk("unwired")
	write(mk("foreign"), "#!/bin/sh\n")
	checkout, release := config.Config{}, config.Config{}
	checkout.Claude.PluginSource = config.PluginSourceCheckout
	release.Claude.PluginSource = config.PluginSourceRelease

	var out strings.Builder
	warnings := printPluginPrePushDoctor(context.Background(), &out, home, checkout, git)
	want := "doctor: pre-push gate=armed plugin=armed hook=" + filepath.Join(armedHooks, "pre-push") + "\n" +
		"doctor: pre-push gate=foreign plugin=foreign a pre-push hook pfm does not own — left as it is\n" +
		"doctor: pre-push gate=UNWIRED plugin=unwired no pre-push hook — run pfm install --yes\n"
	if out.String() != want || warnings != 1 {
		t.Fatalf("checkout host: warnings=%d out=%q, want 1 and %q", warnings, out.String(), want)
	}
	out.Reset()
	ignoring := checkout
	ignoring.Doctor.IgnorePlugins = []string{"unwired"}
	warnings = printPluginPrePushDoctor(context.Background(), &out, home, ignoring, git)
	kept := strings.Replace(
		want,
		"doctor: pre-push gate=UNWIRED plugin=unwired no pre-push hook — run pfm install --yes\n",
		"",
		1,
	)
	if out.String() != kept || warnings != 0 {
		t.Fatalf("unwired ignored: warnings=%d out=%q, want 0 and %q", warnings, out.String(), kept)
	}
	out.Reset()
	warnings = printPluginPrePushDoctor(context.Background(), &out, home, release, git)
	if warnings != 0 || out.String() != "" {
		t.Fatalf("release host: warnings=%d out=%q, want none", warnings, out.String())
	}
	t.Setenv(paths.EnvDevRepoWorkTree, clone)
	t.Setenv(paths.EnvDevRepoGitDir, filepath.Join(clone, ".git"))
	warnings = printPluginPrePushDoctor(context.Background(), &out, home, checkout, git)
	if warnings != 0 || out.String() != "" {
		t.Fatalf("fenced clone: warnings=%d out=%q, want none (install wires nothing there)", warnings, out.String())
	}
}
