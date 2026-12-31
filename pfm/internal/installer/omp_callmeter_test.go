package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// standInCallmeter is the callmeter behind the plugin's launcher: help prints
// its usage, `omp install|uninstall` keeps the extension as callmeter does, and
// fail names the command that exits 1 with stderr "disk full".
type standInCallmeter struct {
	deps.Runner
	usage string
	fail  string
	runs  []string
	env   []string // of the last run
}

const usageWithOMP = "usage: callmeter {hook|omp|version}\n"

func (callmeter *standInCallmeter) Run(
	_ context.Context, argv []string, options deps.RunOptions,
) (deps.RunResult, error) {
	callmeter.env = options.Env
	callmeter.runs = append(callmeter.runs, strings.Join(argv[1:], " "))
	if argv[1] == callmeter.fail {
		return deps.RunResult{ExitCode: 1, Stderr: []byte("disk full\n")}, nil
	}
	if argv[1] == "help" {
		return deps.RunResult{Stdout: []byte(callmeter.usage)}, nil
	}
	extension := filepath.Join(argv[4], "extensions", "callmeter.ts")
	if argv[2] == "install" {
		return deps.RunResult{}, os.WriteFile(extension, []byte("current\n"), 0o600)
	}
	content, err := os.ReadFile(extension)
	if err != nil || string(content) == "mine\n" {
		return deps.RunResult{}, err
	}
	return deps.RunResult{}, os.Remove(extension)
}

// ompCallmeterHost is a host with callmeter behind its plugin (nil for
// no plugin) and two omp homes over one extensions folder.
type ompCallmeterHost struct {
	engine    *engine
	output    *bytes.Buffer
	extension string
	binary    string
}

func newOMPCallmeterHost(t *testing.T, callmeter *standInCallmeter) ompCallmeterHost {
	t.Helper()
	root := t.TempDir()
	seat, plugin := filepath.Join(root, "seat"), filepath.Join(root, "plugin")
	first, second := filepath.Join(root, "agent"), filepath.Join(root, "profiles", "2", "agent")
	makeDirs(t, filepath.Join(first, "extensions"))
	linkFixture(t, filepath.Join(first, "extensions"), filepath.Join(second, "extensions"))
	if callmeter != nil {
		writeFixture(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"version":"1.2.3"}`)
		writeJSONFile(t, filepath.Join(seat, "settings.json"), map[string]any{
			"enabledPlugins": map[string]any{"callmeter@professor": true},
			"env":            map[string]any{"PLUGIN_LOG_DIR": "/plugin-logs"},
		})
		writeJSONFile(t, filepath.Join(seat, "plugins", "installed_plugins.json"), map[string]any{
			"plugins": map[string]any{"callmeter@professor": []any{map[string]any{"installPath": plugin}}},
		})
	}
	output := &bytes.Buffer{}
	return ompCallmeterHost{
		engine: &engine{apply: true, options: Options{
			Mode: ModeApply, Home: root, PrimaryConfigDir: seat, OMPHomes: []string{first, second}, Stdout: output,
			ProcessRunner: callmeter,
			Env:           &paths.MapEnv{Values: map[string]string{"CALLMETER_HOME": filepath.Join(root, "state")}},
		}},
		output:    output,
		extension: filepath.Join(first, "extensions", "callmeter.ts"),
		binary:    filepath.Join(root, "state", "bin", "1.2.3", "callmeter"),
	}
}

// wire runs the step and returns what it printed.
func (host ompCallmeterHost) wire(t *testing.T) string {
	t.Helper()
	host.output.Reset()
	must(t, host.engine.wireOMPCallmeter(t.Context()))
	return host.output.String()
}

// Two homes over one extensions folder are one install; a second run finds it
// current, an older extension is rewritten, and uninstall has callmeter remove it.
func TestOMPCallmeterRoundTrip(t *testing.T) {
	callmeter := &standInCallmeter{usage: usageWithOMP}
	host := newOMPCallmeterHost(t, callmeter)
	home := filepath.Dir(filepath.Dir(host.extension))
	install := ": callmeter omp install --home " + home + "\n"
	if got, want := host.wire(t), "  change  create "+host.extension+install; got != want {
		t.Errorf("first install printed %q, want %q", got, want)
	}
	if got, want := callmeter.runs, []string{"help", "omp install --home " + home}; !slices.Equal(got, want) {
		t.Errorf("callmeter ran %q, want %q", got, want)
	}
	if !slices.Contains(callmeter.env, "PLUGIN_LOG_DIR=/plugin-logs") {
		t.Error("callmeter was not told the log folder Claude Code's settings name")
	}
	if got, want := host.wire(t), "  ok      "+host.extension+"\n"; got != want {
		t.Errorf("second install printed %q, want %q", got, want)
	}
	writeFixture(t, host.extension, "older\n")
	if got, want := host.wire(t), "  change  rewrite "+host.extension+install; got != want {
		t.Errorf("update printed %q, want %q", got, want)
	}

	host.engine.options.Mode = ModeUninstall
	want := "  change  remove " + host.extension + ": callmeter omp uninstall --home " + home + "\n"
	if got := host.wire(t); got != want || pathExists(t, host.extension) {
		t.Errorf("uninstall printed %q, want %q; extension left: %t", got, want, pathExists(t, host.extension))
	}
	if got := host.wire(t); got != "" {
		t.Errorf("uninstall with no extension printed %q", got)
	}
	writeFixture(t, host.extension, "mine\n")
	if got := host.wire(t); !strings.HasPrefix(got, "  skip    callmeter in omp: callmeter kept "+host.extension) {
		t.Errorf("uninstall over the user's own file printed %q", got)
	}
}

func TestOMPCallmeterSkips(t *testing.T) {
	for name, test := range map[string]struct {
		callmeter *standInCallmeter
		want      string
	}{
		"no callmeter":  {nil, "no callmeter plugin enabled and installed in Claude Code"},
		"no subcommand": {&standInCallmeter{usage: "usage: callmeter {hook|compact}\n"}, "callmeter 1.2.3 has no omp subcommand"},
		"no binary":     {&standInCallmeter{fail: "help"}, "disk full"},
	} {
		t.Run(name, func(t *testing.T) {
			host := newOMPCallmeterHost(t, test.callmeter)
			got := host.wire(t)
			if !strings.HasPrefix(got, "  skip    callmeter in omp: ") || !strings.Contains(got, test.want) {
				t.Errorf("install printed %q, want a skip saying %q", got, test.want)
			}
			if pathExists(t, host.extension) {
				t.Error("a skipped step left an extension")
			}
			writeFixture(t, host.extension, "older\n")
			host.engine.options.Mode = ModeUninstall
			if got := host.wire(t); !strings.Contains(got, test.want) ||
				!strings.Contains(got, "left in place: "+host.extension) {
				t.Errorf("uninstall printed %q, want a skip naming the extension it leaves", got)
			}
		})
	}
}

// A failing install is a failure naming callmeter's own words.
func TestOMPCallmeterInstallFails(t *testing.T) {
	host := newOMPCallmeterHost(t, &standInCallmeter{usage: "  omp  record omp chats\n", fail: "omp"})
	home := filepath.Dir(filepath.Dir(host.extension))
	want := "callmeter in omp: omp install --home " + home + `: exit 1 stderr="disk full"`
	if err := host.engine.wireOMPCallmeter(t.Context()); err == nil || err.Error() != want {
		t.Errorf("error = %v, want %s", err, want)
	}
}

// A preview writes nothing and never runs a launcher that would download.
func TestOMPCallmeterPreview(t *testing.T) {
	callmeter := &standInCallmeter{usage: usageWithOMP}
	host := newOMPCallmeterHost(t, callmeter)
	host.engine.apply = false
	if got := host.wire(t); !strings.Contains(got, "once its binary is in place") || len(callmeter.runs) != 0 {
		t.Errorf("a preview before the download printed %q, launcher ran: %t", got, len(callmeter.runs) != 0)
	}
	writeFixture(t, host.binary, "")
	must(t, os.Chmod(host.binary, 0o700))
	if got := host.wire(t); !strings.Contains(got, "  change  callmeter in omp: create "+host.extension) ||
		pathExists(t, host.extension) {
		t.Errorf("preview printed %q, extension written: %t", got, pathExists(t, host.extension))
	}

	host = newOMPCallmeterHost(t, nil)
	host.engine.apply = false
	host.engine.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "callmeter"}}
	if got := host.wire(t); !strings.Contains(got, "once its binary is in place") {
		t.Errorf("a preview that also plans the plugin printed %q", got)
	}
}
