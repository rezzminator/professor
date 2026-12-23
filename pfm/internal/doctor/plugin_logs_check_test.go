package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// pluginLogsFixture is one alpha host: a store and two account config dirs
// (the first linking its settings.json to the store's) and a source clone
// whose marketplace lists alpha-plug.
type pluginLogsFixture struct {
	home, store, linked, own, clone, folder string
}

func writePluginLogsFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func pluginLogSettings(t *testing.T, path, value string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"env": map[string]string{claudelaunch.PluginLogDirEnv: value}})
	if err != nil {
		t.Fatal(err)
	}
	writePluginLogsFile(t, path, string(raw))
}

// pluginLogsMarketplace rewrites the source clone's marketplace to list names.
func pluginLogsMarketplace(t *testing.T, fixture pluginLogsFixture, names ...string) {
	t.Helper()
	plugins := make([]any, 0, len(names))
	for _, name := range names {
		plugins = append(plugins, map[string]string{"name": name, "source": "./plugins/" + name + "/plugins/" + name})
	}
	raw, err := json.Marshal(map[string]any{"name": "professor", "plugins": plugins})
	if err != nil {
		t.Fatal(err)
	}
	writePluginLogsFile(t, filepath.Join(fixture.clone, ".claude-plugin", "marketplace.json"), string(raw))
}

func newPluginLogsFixture(t *testing.T) pluginLogsFixture {
	t.Helper()
	home := t.TempDir()
	fixture := pluginLogsFixture{
		home:   home,
		store:  filepath.Join(home, ".claude"),
		linked: filepath.Join(home, ".cc", "1"),
		own:    filepath.Join(home, ".cc", "2"),
		clone:  filepath.Join(home, "clone"),
		folder: filepath.Join(home, "plugin-logs"),
	}
	writePluginLogsFile(t, filepath.Join(fixture.clone, ".claude-plugin", "marketplace.json"),
		`{"name":"professor","plugins":[{"name":"alpha-plug","source":"./plugins/alpha-plug/plugins/alpha-plug"}]}`)
	pluginLogSettings(t, filepath.Join(fixture.store, "settings.json"), fixture.folder)
	pluginLogSettings(t, filepath.Join(fixture.own, "settings.json"), fixture.folder)
	if err := os.MkdirAll(fixture.linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(
		filepath.Join(fixture.store, "settings.json"),
		filepath.Join(fixture.linked, "settings.json"),
	); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(fixture.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// TestPluginLogsDoctor: on a checkout host the plugin_logs rows print ok only
// for a host whose every config dir sets one absolute, usable folder, with no
// fallback rows; each broken
// state prints its own line, a failed read a failure, never a missing value;
// a release build prints one untallied does-not-apply line.
func TestPluginLogsDoctor(t *testing.T) {
	var parseErr any
	jsonErr := json.Unmarshal([]byte("{"), &parseErr).Error()
	for _, test := range []struct {
		name               string
		release            bool
		ignored            ignoredPlugins
		mutate             func(t *testing.T, fixture pluginLogsFixture)
		want               func(fixture pluginLogsFixture) string
		warnings, failures int
	}{
		{
			name:    "claude.pluginSource release does not apply",
			release: true,
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				writePluginLogsFile(t, filepath.Join(fixture.own, "settings.json"), "{")
			},
			want: func(pluginLogsFixture) string {
				return "doctor: plugin_logs does not apply: claude.pluginSource is release\n"
			},
		},
		{
			name: "a healthy host is ok",
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs ok: PLUGIN_LOG_DIR=" + fixture.folder + " in every config dir\n"
			},
		},
		{
			name: "missing from one config dir's own settings.json",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				writePluginLogsFile(t, filepath.Join(fixture.own, "settings.json"), `{"env":{"OTHER":"x"}}`)
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs PLUGIN_LOG_DIR is missing for config dir " + fixture.own + ": " +
					filepath.Join(fixture.own, "settings.json") +
					" sets no env.PLUGIN_LOG_DIR — set it to the shared log folder\n"
			},
			warnings: 1,
		},
		{
			name: "missing because a config dir has no settings.json",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				if err := os.Remove(filepath.Join(fixture.own, "settings.json")); err != nil {
					t.Fatal(err)
				}
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs PLUGIN_LOG_DIR is missing for config dir " + fixture.own + ": no " +
					filepath.Join(fixture.own, "settings.json") +
					" — set env.PLUGIN_LOG_DIR in it to the shared log folder\n"
			},
			warnings: 1,
		},
		{
			name: "values differ across config dirs",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				other := filepath.Join(fixture.home, "other-logs")
				if err := os.MkdirAll(other, 0o700); err != nil {
					t.Fatal(err)
				}
				pluginLogSettings(t, filepath.Join(fixture.own, "settings.json"), other)
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs PLUGIN_LOG_DIR differs across config dirs: " +
					fixture.store + "=" + fixture.folder + " " + fixture.linked + "=" + fixture.folder + " " +
					fixture.own + "=" + filepath.Join(fixture.home, "other-logs") +
					" — set one folder in all of them\n"
			},
			warnings: 1,
		},
		{
			name: "two spellings of one folder are one value",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				pluginLogSettings(t, filepath.Join(fixture.own, "settings.json"), fixture.folder+"/")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs ok: PLUGIN_LOG_DIR=" + fixture.folder + " in every config dir\n"
			},
		},
		{
			name: "file-derived text prints escaped, never a forged line",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				forged := filepath.Join(fixture.store, "absent") + "\ndoctor: plugin_logs ok"
				pluginLogSettings(t, filepath.Join(fixture.store, "settings.json"), forged)
				pluginLogSettings(t, filepath.Join(fixture.own, "settings.json"), forged)
			},
			want: func(fixture pluginLogsFixture) string {
				escaped := filepath.Join(fixture.store, "absent") + `\ndoctor: plugin_logs ok`
				return `doctor: plugin_logs no log folder at ` + escaped + ` — create it: mkdir -p ` + escaped + "\n"
			},
			warnings: 1,
		},
		{
			name: "an invalid shared settings.json is a failure for every dir on it",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				writePluginLogsFile(t, filepath.Join(fixture.store, "settings.json"), "{")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs could not read PLUGIN_LOG_DIR for config dir " + fixture.store + ", " +
					fixture.linked + ": parse " + filepath.Join(fixture.store, "settings.json") + ": " + jsonErr + "\n"
			},
			failures: 1,
		},
		{
			name: "a relative value is not probed",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				pluginLogSettings(t, filepath.Join(fixture.store, "settings.json"), "plugin-logs")
				pluginLogSettings(t, filepath.Join(fixture.own, "settings.json"), "plugin-logs")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs PLUGIN_LOG_DIR \"plugin-logs\" for config dir " + fixture.store + ", " +
					fixture.linked + ", " + fixture.own +
					" is not an absolute path — plugins resolve it from wherever they run\n"
			},
			warnings: 1,
		},
		{
			name: "no log folder",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				if err := os.Remove(fixture.folder); err != nil {
					t.Fatal(err)
				}
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs no log folder at " + fixture.folder + " — create it: mkdir -p " +
					fixture.folder + "\n"
			},
			warnings: 1,
		},
		{
			name: "the log folder is a file",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				if err := os.Remove(fixture.folder); err != nil {
					t.Fatal(err)
				}
				writePluginLogsFile(t, fixture.folder, "x")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs the log folder " + fixture.folder +
					" is not a directory — replace it with one\n"
			},
			failures: 1,
		},
		{
			name: "rows stranded in a fallback while the variable is set",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				logs := filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs")
				writePluginLogsFile(t, filepath.Join(logs, "errors.jsonl"), "{\"a\":1}\n\n{\"a\":2}\n")
				writePluginLogsFile(t, filepath.Join(logs, "info.jsonl"), "{\"a\":3}")
				writePluginLogsFile(t, filepath.Join(logs, "errors.jsonl.1"), "{\"a\":0}\n")
				writePluginLogsFile(t, filepath.Join(logs, "warnings.jsonl.5"), "{\"a\":5}\n")
				writePluginLogsFile(t, filepath.Join(logs, "debug.jsonl"), "{\"a\":6}\n")
				writePluginLogsFile(t, filepath.Join(logs, "info.jsonl.tmp"), "not a generation\n")
				writePluginLogsFile(t, filepath.Join(logs, "notes.txt"), "not a row\n")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs plugin alpha-plug: 6 rows stranded in its fallback " +
					filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs") +
					" while PLUGIN_LOG_DIR is set — move them to the log folder\n"
			},
			warnings: 1,
		},
		{
			name:    "an ignored plugin's stranded and unreadable fallback adds nothing",
			ignored: ignoredPlugins{"alpha-plug"},
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				logs := filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs")
				writePluginLogsFile(t, filepath.Join(logs, "errors.jsonl"), "{\"a\":1}\n")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs ok: PLUGIN_LOG_DIR=" + fixture.folder + " in every config dir\n"
			},
		},
		{
			name: "callmeter's fallback is the shared one, whatever CALLMETER_HOME and XDG_STATE_HOME say",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				pluginLogsMarketplace(t, fixture, "alpha-plug", "callmeter")
				t.Setenv("CALLMETER_HOME", filepath.Join(fixture.home, "meter"))
				t.Setenv("XDG_STATE_HOME", filepath.Join(fixture.home, "xdg"))
				writePluginLogsFile(t, filepath.Join(fixture.home, "meter", "logs", "info.jsonl"), "{}\n")
				writePluginLogsFile(t, filepath.Join(fixture.home, "xdg", "callmeter", "logs", "info.jsonl"), "{}\n")
				writePluginLogsFile(t,
					filepath.Join(fixture.home, ".local", "state", "callmeter", "logs", "errors.jsonl"), "{}\n")
			},
			want: func(fixture pluginLogsFixture) string {
				return "doctor: plugin_logs plugin callmeter: 1 rows stranded in its fallback " +
					filepath.Join(fixture.home, ".local", "state", "callmeter", "logs") +
					" while PLUGIN_LOG_DIR is set — move them to the log folder\n"
			},
			warnings: 1,
		},
		{
			name: "a fallback log that is not a regular file is a failure to count",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				logs := filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs")
				if err := os.MkdirAll(logs, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(os.DevNull, filepath.Join(logs, "errors.jsonl")); err != nil {
					t.Fatal(err)
				}
			},
			want: func(fixture pluginLogsFixture) string {
				logs := filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs")
				return "doctor: plugin_logs plugin alpha-plug: could not count the rows in its fallback " + logs + ": " +
					filepath.Join(logs, "errors.jsonl") + " is not a regular file\n"
			},
			failures: 1,
		},
		{
			name: "fallback rows are not judged while the variable is unset",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				for _, path := range []string{fixture.store, fixture.own} {
					writePluginLogsFile(t, filepath.Join(path, "settings.json"), "{}")
				}
				writePluginLogsFile(t,
					filepath.Join(fixture.home, ".local", "state", "alpha-plug", "logs", "errors.jsonl"), "{}\n")
			},
			want: func(fixture pluginLogsFixture) string {
				line := func(dirs, settings string) string {
					return "doctor: plugin_logs PLUGIN_LOG_DIR is missing for config dir " + dirs + ": " + settings +
						" sets no env.PLUGIN_LOG_DIR — set it to the shared log folder\n"
				}
				return line(fixture.store+", "+fixture.linked, filepath.Join(fixture.store, "settings.json")) +
					line(fixture.own, filepath.Join(fixture.own, "settings.json"))
			},
			warnings: 2,
		},
		{
			name: "an unreadable marketplace list is a failure to look, not a clean fallback",
			mutate: func(t *testing.T, fixture pluginLogsFixture) {
				t.Helper()
				writePluginLogsFile(t, filepath.Join(fixture.clone, ".claude-plugin", "marketplace.json"), "{")
			},
			want: func(fixture pluginLogsFixture) string {
				listErr := "parse the marketplace plugin list " +
					filepath.Join(fixture.clone, ".claude-plugin", "marketplace.json") + ": " + jsonErr
				return "doctor: plugin_logs fallback logs not checked: " + listErr + "\n"
			},
			failures: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newPluginLogsFixture(t)
			if test.mutate != nil {
				test.mutate(t, fixture)
			}
			build := installer.ClaudePluginBuild{
				FromCheckout: !test.release,
				Home:         fixture.home,
				SourceRepo:   fixture.clone,
			}
			var stdout bytes.Buffer
			tally := &doctorTally{ignored: test.ignored}
			printPluginLogsDoctor(&stdout, []string{fixture.store, fixture.linked, fixture.own}, build,
				unix.Access, tally)
			if got, want := stdout.String(), test.want(fixture); got != want {
				t.Fatalf("output:\n%s\nwant:\n%s", got, want)
			}
			if tally.warnings != test.warnings || tally.failures != test.failures {
				t.Fatalf("tally warnings=%d failures=%d, want %d and %d", tally.warnings, tally.failures,
					test.warnings, test.failures)
			}
		})
	}
}

// TestPluginLogFolderGap: a folder the kernel refuses rwx on is unusable, a
// failure distinct from one not there yet; a usable folder has no gap.
func TestPluginLogFolderGap(t *testing.T) {
	folder := t.TempDir()
	refuse := func(string, uint32) error { return unix.EACCES }
	gap, failure := pluginLogFolderGap(folder, refuse)
	if want := "the log folder " + folder + " is unreadable or unwritable: permission denied — grant this user rwx on it"; gap != want ||
		!failure {
		t.Fatalf("refused folder gap=%q failure=%v, want %q and a failure", gap, failure, want)
	}
	if gap, failure := pluginLogFolderGap(folder, unix.Access); gap != "" || failure {
		t.Fatalf("usable folder gap=%q failure=%v, want none", gap, failure)
	}
	link := filepath.Join(folder, "link")
	if err := os.Symlink(filepath.Join(folder, "gone"), link); err != nil {
		t.Fatal(err)
	}
	if gap, failure := pluginLogFolderGap(link, refuse); gap != "the log folder "+link+
		" is a link to a missing target — point it at a directory" || !failure {
		t.Fatalf("dangling link gap=%q failure=%v, want a dangling-link failure", gap, failure)
	}
	absent := filepath.Join(folder, "absent")
	if gap, failure := pluginLogFolderGap(
		absent,
		refuse,
	); !strings.HasPrefix(gap, "no log folder at "+absent) ||
		failure {
		t.Fatalf("absent folder gap=%q failure=%v, want a no-log-folder warning", gap, failure)
	}
}

func TestCheckoutInstallSatisfiesPluginLogsDoctor(t *testing.T) {
	fixture := newPluginLogsFixture(t)
	for _, dir := range []string{fixture.store, fixture.own} {
		writePluginLogsFile(t, filepath.Join(dir, "settings.json"), `{"env":{"OTHER":"keep"}}`)
	}
	_, engineSync := testjail.FakeEngineSyncRunner(t, `{"ok":true,"events":[],"error":""}`, 0)
	// The ambient table holds another suite's painter, as the fence's /proc does
	// under a parallel gate; the install reads only the empty table it is given.
	t.Setenv(paths.EnvProcRoot, ambientHerdrIndicatorTable(t))
	if _, err := installer.Run(
		context.Background(),
		installer.Options{
			EngineSyncRunner:          engineSync,
			Home:                      fixture.home,
			ConfigDir:                 fixture.store,
			RosterConfigDirs:          []string{fixture.linked, fixture.own},
			SourceRepo:                fixture.clone,
			ClaudePluginsFromCheckout: true,
			Mode:                      installer.ModeApply,
			ProcRoot:                  t.TempDir(),
			Runner:                    healthyServiceManager{},
			Stdout:                    io.Discard,
		},
	); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	tally := &doctorTally{}
	printPluginLogsDoctor(
		&out,
		[]string{fixture.store, fixture.linked, fixture.own},
		installer.ClaudePluginBuild{Home: fixture.home, FromCheckout: true, SourceRepo: fixture.clone},
		unix.Access,
		tally,
	)
	if got, want := rooted(
		out.String(),
		fixture.home,
	), "doctor: plugin_logs ok: PLUGIN_LOG_DIR={root}/.local/state/pfm/plugin-logs in every config dir\n"; tally.failures != 0 || tally.warnings != 0 ||
		got != want {
		t.Errorf("failures=%d warnings=%d output = %q, want %q", tally.failures, tally.warnings, got, want)
	}
}

// healthyServiceManager answers the installer's systemctl and launchctl calls
// as a healthy user manager would, so an apply never bootstraps a fixture
// agent into the real launchd gui domain or systemd user manager.
type healthyServiceManager struct{}

func (healthyServiceManager) Run(_ context.Context, name string, args ...string) error {
	_, err := healthyServiceManager{}.Output(context.Background(), name, args...)
	return err
}

func (healthyServiceManager) Output(_ context.Context, name string, args ...string) ([]byte, error) {
	switch {
	case name == "systemctl" && len(args) > 0 && strings.HasSuffix(args[len(args)-1], ".service"):
		// A oneshot between runs: the install gate refuses while one runs.
		return []byte("inactive\n"), nil
	case name == "systemctl":
		return []byte("active\n"), nil
	case name == "launchctl":
		return []byte("state = not running\n"), nil
	}
	return nil, fmt.Errorf("%s %s: not a service manager command this fixture answers", name, strings.Join(args, " "))
}

// ambientHerdrIndicatorTable stages a process table holding one running
// `pfm internal herdr-indicators`, the painter a parallel package starts.
func ambientHerdrIndicatorTable(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	process := filepath.Join(root, "4242")
	if err := os.MkdirAll(process, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"cmdline": "pfm\x00internal\x00herdr-indicators\x00",
		"stat":    "4242 (pfm) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 100\n",
	} {
		if err := os.WriteFile(filepath.Join(process, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
