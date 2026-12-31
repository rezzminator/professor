package doctor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestDoctorReadsTheOMPStore(t *testing.T) {
	home := t.TempDir()
	machine := pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: home}}}
	row := func(machine pfmconfig.Config) (string, int) {
		var stdout bytes.Buffer
		warnings := printOMPStoreDoctor(&stdout, machine)
		return stdout.String(), warnings
	}
	if got, warnings := row(pfmconfig.Config{}); got != "doctor: omp store=absent\n" || warnings != 0 {
		t.Errorf("no account: %q, %d", got, warnings)
	}
	if got, warnings := row(machine); got != "doctor: omp store=healthy account=1\n" || warnings != 0 {
		t.Errorf("an account with no session: %q, %d", got, warnings)
	}
	second := pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: home}, {ID: 2, Home: t.TempDir()}}}
	if got, warnings := row(second); warnings != 1 || !strings.Contains(got, "store=apart account=2 ") ||
		!strings.Contains(got, "entries=sessions,") {
		t.Errorf("a second account that shares nothing: %q, %d", got, warnings)
	}
	path := filepath.Join(home, "sessions", "-fixture", "2030-01-02T03-04-05-006Z_a.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("no session\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, warnings := row(machine); warnings != 1 ||
		!strings.HasPrefix(got, "doctor: omp store=unhealthy account=1 unreadable=1 error=") {
		t.Errorf("a file with no header: %q, %d", got, warnings)
	}
}

// ompListRunner is omp's `config list`, or its failure when listed is empty.
type ompListRunner struct {
	deps.Runner
	listed string
}

func (runner *ompListRunner) Run(context.Context, []string, deps.RunOptions) (deps.RunResult, error) {
	if runner.listed == "" {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("config is locked")}, nil
	}
	return deps.RunResult{Stdout: []byte(runner.listed)}, nil
}

// TestDoctorChecksOMPSettings: a home is held to omp.settings alone, the row naming keys and no value.
func TestDoctorChecksOMPSettings(t *testing.T) {
	home := t.TempDir()
	ordered := map[string]any{"some.token": "abc", "tui.screen": "inline", "task.maxConcurrency": nil}
	for _, tc := range []struct {
		name, listed, want string
		settings           map[string]any
		warnings           int
	}{
		{name: "nothing ordered", settings: map[string]any{"tui.screen": nil}},
		{
			name: "held", settings: ordered, listed: `{"some.token":{"value":"abc"},"tui.screen":{"value":"inline"}}`,
			want: "doctor: omp settings=ordered home=" + home + " keys=2\n",
		},
		{
			name: "others", settings: ordered, listed: `{"some.token":{"value":"xyz"}}`, warnings: 1,
			want: "doctor: omp settings=differ home=" + home + " keys=some.token,tui.screen: not what omp.settings " +
				"orders — fix: run pfm install --yes\n",
		},
		{
			name: "omp fails", settings: ordered, warnings: 1,
			want: "doctor: omp settings=unknown home=" + home + " error=\"omp config list --scope=global --json in " +
				home + ": exit 1: config is locked\"\n",
		},
	} {
		machine := pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: home}}}
		machine.OMP.Settings = tc.settings
		var stdout bytes.Buffer
		warnings := printOMPSettingsDoctor(t.Context(), &stdout, machine, &ompListRunner{listed: tc.listed})
		if stdout.String() != tc.want || warnings != tc.warnings {
			t.Errorf(
				"%s: printed %q with %d warnings, want %q with %d",
				tc.name,
				stdout.String(),
				warnings,
				tc.want,
				tc.warnings,
			)
		}
	}
}

// helpRunner is a callmeter that prints usage.
type helpRunner struct {
	deps.Runner
	usage string
}

func (runner *helpRunner) Run(context.Context, []string, deps.RunOptions) (deps.RunResult, error) {
	return deps.RunResult{Stdout: []byte(runner.usage)}, nil
}

// callmeter's extension is asked for only where a callmeter that knows omp is, once per extensions folder.
func TestDoctorChecksCallmeterInOMP(t *testing.T) {
	root := t.TempDir()
	seat, plugin, agent := filepath.Join(root, "seat"), filepath.Join(root, "plugin"), filepath.Join(root, "agent")
	second := filepath.Join(root, "second")
	extension := filepath.Join(agent, "extensions", "callmeter.ts")
	for _, dir := range []string{filepath.Dir(extension), second} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Dir(extension), filepath.Join(second, "extensions")); err != nil {
		t.Fatal(err)
	}
	runtime := pfmconfig.Runtime{Config: pfmconfig.Config{
		OMPAccounts: []pfmconfig.OMPAccount{{ID: 1, Home: agent}, {ID: 2, Home: second}},
	}}
	runtime.Paths.Home = root
	runner := &helpRunner{}
	check := func(want string, wantWarnings int) {
		t.Helper()
		var stdout bytes.Buffer
		warnings := printOMPCallmeterDoctor(t.Context(), &stdout, runtime, Dependencies{
			Env:    &paths.MapEnv{Values: map[string]string{"CALLMETER_HOME": filepath.Join(root, "state")}},
			Runner: runner,
		}, nil, []string{seat})
		if stdout.String() != want || warnings != wantWarnings {
			t.Errorf("printed %q with %d warnings, want %q with %d", stdout.String(), warnings, want, wantWarnings)
		}
	}
	binary := filepath.Join(root, "state", "bin", "1.2.3", "callmeter")
	check("", 0)
	writeFile(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"version":"1.2.3"}`)
	writeFile(t, filepath.Join(seat, "settings.json"), `{"enabledPlugins":{"callmeter@professor":true}}`)
	writeFile(t, filepath.Join(seat, "plugins", "installed_plugins.json"),
		`{"plugins":{"callmeter@professor":[{"installPath":"`+plugin+`"}]}}`)
	check("", 0) // enabled, its binary not downloaded yet
	writeFile(t, binary, "")
	if err := os.Chmod(binary, 0o700); err != nil {
		t.Fatal(err)
	}
	runner.usage = "usage: callmeter {hook|version}\n"
	check("doctor: omp callmeter=unsupported: callmeter 1.2.3 does not record omp chats\n", 0)
	runner.usage = "usage: callmeter {hook|omp|version}\n"
	check("doctor: omp callmeter=missing path="+extension+
		": omp chats are not recorded — fix: run pfm install --yes\n", 1)
	writeFile(t, extension, "// callmeter\n")
	check("doctor: omp callmeter=installed path="+extension+"\n", 0)
}
