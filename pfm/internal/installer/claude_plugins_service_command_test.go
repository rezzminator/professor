package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// fakeDaemon is the running harvester daemon a harvester binary's commands
// meet; bytes is what it runs, empty from a release that names none.
type fakeDaemon struct{ version, bytes string }

// harvesterRunner plays the harvester binary and launcher beside goRunner. The
// binary's version is its directory's name and its bytes the file's.
type harvesterRunner struct {
	goRunner
	daemon *fakeDaemon
	// old: the binary lacks replace-daemon and executable_sha256.
	old bool
	// stuck: a replacement is answered, the daemon stays.
	stuck bool
	// started is when the daemon came up; zero, a status that does not say.
	started time.Time
	// released is what the launcher downloads over other bytes.
	released string
	ran      []string
	env      []string
}

func (runner *harvesterRunner) Run(
	ctx context.Context,
	argv []string,
	options deps.RunOptions,
) (deps.RunResult, error) {
	if filepath.Base(argv[0]) != harvesterPlugin {
		return runner.goRunner.Run(ctx, argv, options)
	}
	runner.ran, runner.env = append(runner.ran, strings.Join(argv[1:], " ")), options.Env
	if argv[1] == "version" { // the launcher
		if !slices.Contains(options.Env, "HARVESTER_VERIFY_BINARY=1") {
			return deps.RunResult{}, errors.New("launcher not asked to verify the binary")
		}
		home := ""
		for _, entry := range options.Env {
			if value, ok := strings.CutPrefix(entry, "HARVESTER_HOME="); ok {
				home = value
			}
		}
		binary := filepath.Join(home, "bin", "0.6.0", harvesterPlugin)
		return deps.RunResult{}, errors.Join(os.MkdirAll(filepath.Dir(binary), 0o700),
			os.WriteFile(binary, []byte(runner.released), 0o600))
	}
	raw, err := os.ReadFile(argv[0])
	if err != nil {
		return deps.RunResult{ExitCode: -1}, err
	}
	own := fakeDaemon{version: filepath.Base(filepath.Dir(argv[0])), bytes: string(raw)}
	swap := func() {
		if !runner.stuck {
			runner.daemon = &own
		}
	}
	switch command := strings.Join(argv[1:], " "); {
	case command == "replace-daemon --json" && runner.old:
		return deps.RunResult{
			ExitCode: 1,
			Stdout:   []byte(`[{"source":"replace-daemon","error_kind":"ambiguous"}]`),
		}, nil
	case command == "replace-daemon --json" && runner.daemon == nil:
		return deps.RunResult{Stdout: []byte(`{"state":"absent"}`)}, nil
	case command == "replace-daemon --json" && *runner.daemon == own:
		return deps.RunResult{Stdout: []byte(`{"state":"current"}`)}, nil
	case command == "replace-daemon --json":
		previous := runner.daemon.version
		swap()
		return deps.RunResult{Stdout: []byte(`{"state":"replaced","previous_version":"` + previous + `"}`)}, nil
	case command == "mcp":
		own.bytes = ""
		swap()
		return deps.RunResult{}, nil
	case command == "status --json" && runner.daemon == nil:
		return deps.RunResult{
			ExitCode: 1,
			Stdout:   []byte(`{"error":"harvester daemon is absent at /s","running":false}`),
		}, nil
	case command == "status --json":
		status := map[string]any{"version": runner.daemon.version, "pid": 7}
		if !runner.started.IsZero() {
			status["started"] = runner.started
		}
		if runner.daemon.bytes != "" {
			status["executable_sha256"] = testSHA256(runner.daemon.bytes)
		}
		body, err := json.Marshal(status)
		return deps.RunResult{Stdout: body}, err
	default:
		return deps.RunResult{}, fmt.Errorf("unexpected harvester command %q", command)
	}
}

// TestPluginServiceSwap: the service ends on the build installed or the swap
// fails naming what runs, what was expected and the repair.
func TestPluginServiceSwap(t *testing.T) {
	const absent = "  ok      harvester daemon not running: nothing to replace, its next start runs 0.6.0\n"
	for _, test := range []struct {
		name     string
		daemon   *fakeDaemon
		old      bool
		stuck    bool
		before   bool // the daemon came up before the binary was put in place
		wantLine string
		wantErr  string
		wantRan  []string
	}{
		{
			name: "an older version", daemon: &fakeDaemon{"0.5.4", ""},
			wantLine: "  change  harvester daemon runs 0.6.0 (pid 7), swapped in for 0.5.4: calls in flight finish on the old daemon\n",
			wantRan:  []string{"replace-daemon --json", "status --json"},
		},
		{
			name: "the same version of other bytes", daemon: &fakeDaemon{"0.6.0", "earlier"},
			wantLine: "  change  harvester daemon runs 0.6.0 (pid 7), swapped in for 0.6.0: calls in flight finish on the old daemon\n",
			wantRan:  []string{"replace-daemon --json", "status --json"},
		},
		{
			name: "the build installed", daemon: &fakeDaemon{"0.6.0", "new"},
			wantLine: "  ok      harvester daemon runs 0.6.0 (pid 7), the build installed\n",
			wantRan:  []string{"replace-daemon --json", "status --json"},
		},
		{name: "none runs", wantLine: absent, wantRan: []string{"replace-daemon --json", "status --json"}},
		{
			name: "a swap that did not take", daemon: &fakeDaemon{"0.5.4", ""}, stuck: true,
			wantErr: "harvester daemon runs 0.5.4 (pid 7), expected 0.6.0 from {binary} — run {binary} replace-daemon --json",
		},
		{
			name: "a swap that left the same version's other build", daemon: &fakeDaemon{"0.6.0", "earlier"}, stuck: true,
			wantErr: "harvester daemon runs 0.6.0 of another build (pid 7), expected 0.6.0 from {binary} — run {binary} replace-daemon --json",
		},
		{
			name: "a release without the command, older daemon", daemon: &fakeDaemon{"0.5.4", ""}, old: true,
			wantLine: "  change  harvester daemon runs 0.6.0 (pid 7), swapped in for 0.5.4: calls in flight finish on the old daemon\n",
			wantRan:  []string{"replace-daemon --json", "status --json", "mcp", "status --json"},
		},
		{
			name: "a release without the command, same version", daemon: &fakeDaemon{"0.6.0", ""}, old: true,
			wantLine: "  ok      harvester daemon runs 0.6.0 (pid 7), the version installed; this release names no build to compare\n",
			wantRan:  []string{"replace-daemon --json", "status --json", "status --json"},
		},
		{
			name: "a release without the command put over the same version's other build", daemon: &fakeDaemon{"0.6.0", ""},
			old: true, before: true,
			wantErr: "harvester daemon runs 0.6.0 of another build (pid 7), expected 0.6.0 from {binary} — run {binary} stop",
		},
		{
			name: "a release without the command, none runs", old: true,
			wantLine: absent, wantRan: []string{"replace-daemon --json", "status --json", "status --json"},
		},
		{
			name: "a release without the command, newer daemon", daemon: &fakeDaemon{"0.7.0", ""}, old: true, stuck: true,
			wantErr: "harvester daemon runs 0.7.0 (pid 7), expected 0.6.0 from {binary} — run {binary} stop",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "bin", "0.6.0", harvesterPlugin)
			writeFixture(t, binary, "new")
			var out bytes.Buffer
			runner := &harvesterRunner{daemon: test.daemon, old: test.old, stuck: test.stuck}
			info, err := os.Stat(binary)
			if err != nil {
				t.Fatal(err)
			}
			runner.started = info.ModTime().Add(time.Second)
			if test.before {
				runner.started = info.ModTime().Add(-time.Second)
			}
			inst := &engine{options: Options{
				ProcessRunner: runner, Stdout: &out, Env: &paths.MapEnv{},
				ClaudeEnv: map[string]string{"PLUGIN_LOG_DIR": "/logs"},
			}, apply: true}
			command := pluginServiceCommand{
				installer: inst, ctx: context.Background(), name: harvesterPlugin, binary: binary, version: "0.6.0",
			}
			err = command.swap(pluginServices[harvesterPlugin])
			if test.wantErr != "" {
				if want := strings.ReplaceAll(test.wantErr, "{binary}", binary); err == nil || err.Error() != want {
					t.Fatalf("err = %v\nwant  %s", err, want)
				}
				return
			}
			if err != nil || out.String() != test.wantLine {
				t.Fatalf("err = %v, printed %q, want %q", err, out.String(), test.wantLine)
			}
			if !slices.Equal(runner.ran, test.wantRan) {
				t.Fatalf("ran %q, want %q", runner.ran, test.wantRan)
			}
			if !slices.Contains(runner.env, "PLUGIN_LOG_DIR=/logs") {
				t.Fatalf("the service's environment lacks claude.env: %q", runner.env)
			}
		})
	}
}
