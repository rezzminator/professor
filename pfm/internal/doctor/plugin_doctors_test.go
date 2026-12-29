package doctor

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestPrintPluginDoctors runs the doctors of a store and an account sharing
// its plugins dir: every enabled, installed {name}@professor plugin's doctor
// runs once, in its root, with its window and environment, and each line it
// prints, or the FAIL line naming what broke it, lands in the output and the
// tally; a disabled, uninstalled or other marketplace's plugin runs nothing. A
// plugin a directory marketplace lists runs from that folder, the copy Claude
// Code loads, never its cache installPath; the config dir's settings env
// reaches the doctor as it reaches the plugin's hooks, winning over pfm's own,
// except the contract's variables and a non-string member; its window starts no
// earlier than the copy's last refresh, a same-version update's only trace.
func TestPrintPluginDoctors(t *testing.T) {
	home := t.TempDir()
	store, account := filepath.Join(home, ".claude"), filepath.Join(home, ".cc", "1")
	logs := filepath.Join(home, "logs")
	cache := func(name string) string { return filepath.Join(store, "plugins", "cache", "professor", name, "1.0") }
	dev := filepath.Join(home, ".local", "share", "professor-dev")
	root := func(name string) string {
		if name == "healthy" {
			return filepath.Join(dev, "plugins", "healthy")
		}
		return cache(name)
	}
	fill := strings.NewReplacer("{store}", store, "{account}", account, "{home}", home)
	enabled := map[string]string{
		"healthy": "true", "warn": "true", "failing": "true", "broke": "true", "exit1": "true", "grammar": "true",
		"silent": "true", "hung": "true", "missing": "true", "plain": "true", "off": "false", "gone": "true",
		"signal": "true", "long": "true", "badstamp": "true", "blank": "true",
	}
	var keys, installs []string
	for name, value := range enabled {
		keys = append(keys, `"`+name+`@professor":`+value)
		if name == "gone" {
			continue
		}
		stamp := `"installedAt":"2026-10-01T00:00:00Z","lastUpdated":"2026-11-20T00:00:00Z"`
		switch name {
		case "healthy":
			stamp = `"installedAt":"2026-10-01T00:00:00Z","lastUpdated":"2026-12-01T04:47:01.154Z"`
		case "warn":
			stamp = `"installedAt":"2026-12-01T10:00:00Z"`
		case "badstamp":
			stamp = `"installedAt":"2026-12-01T09:00:00Z","lastUpdated":"yesterday"`
		}
		entries := `{"scope":"user","installPath":"` + cache(name) + `",` + stamp + `}`
		switch name {
		case "badstamp":
			entries = `{"installPath":"` + cache(name) + `",` + stamp + `}`
		case "warn":
			entries += `,{"scope":"project","projectPath":"/work","installPath":"` + cache(name) + `-project"},` +
				`{"scope":"local","projectPath":"/work","installPath":"` + cache(name) + `-local"}`
		case "healthy":
			entries += `,{"scope":"project","projectPath":"/work","installPath":"` + cache(name) + `-project",` +
				`"lastUpdated":"2026-12-01T07:00:00Z"}`
		}
		installs = append(installs, `"`+name+`@professor":[`+entries+`]`)
	}
	keys = append(keys, `"healthy@other":true`)
	installs = append(installs, `"healthy@other":[{"scope":"user","installPath":"`+filepath.Join(home, "other")+`"}]`)
	writeTestFile(t, filepath.Join(store, "settings.json"), `{"enabledPlugins":{`+strings.Join(keys, ",")+
		`},"env":{"PLUGIN_LOG_DIR":"`+logs+`","TOOL_BIN":"/opt/tool","TMPDIR":"/settings/tmp","HOME":"/elsewhere",`+
		`"COUNT":3,"FLAG":false,"MILLION":1000000,"BIG":9007199254740993,"FRACTION":1.50,"UNSET":null,"LIST":["x"],"MAP":{"a":1}}}`)
	writeTestFile(t, filepath.Join(store, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{`+strings.Join(installs, ",")+`}}`)
	writeTestFile(t, filepath.Join(store, "plugins", "known_marketplaces.json"),
		`{"professor":{"source":{"source":"directory","path":"`+dev+`"},"installLocation":"`+dev+`"}}`)
	writeTestFile(t, filepath.Join(dev, ".claude-plugin", "marketplace.json"),
		`{"name":"professor","plugins":[{"name":"healthy","source":"./plugins/healthy"}]}`)
	copied := filepath.Join(dev, "plugins", "healthy", ".claude-plugin", "plugin.json")
	writeTestFile(t, copied, `{"name":"healthy"}`)
	copiedAt := time.Date(2026, 12, 1, 6, 0, 0, 500_000_000, time.UTC)
	must(t, os.Chtimes(copied, copiedAt, copiedAt))
	writeTestFile(t, filepath.Join(account, "settings.json"), `{"enabledPlugins":{`+strings.Join(keys, ",")+`}}`)
	must(t, os.Symlink(filepath.Join(store, "plugins"), filepath.Join(account, "plugins")))
	for _, name := range []string{
		"healthy", "warn", "failing", "broke", "exit1", "grammar", "silent", "hung", "plain", "off", "signal", "long", "badstamp",
		"blank",
	} {
		mode := os.FileMode(0o755)
		if name == "plain" {
			mode = 0o644
		}
		doctor := filepath.Join(root(name), "libexec", "doctor")
		mkdir(t, filepath.Dir(doctor))
		must(t, testjail.WriteExecutableNeverRun(doctor, []byte("#!/bin/sh\n"), mode))
	}
	runner := &deps.FakeRunner{}
	answer := func(name, stdout, stderr string, exit int) {
		runner.Script([]string{filepath.Join(root(name), "libexec", "doctor")},
			deps.RunResult{Stdout: []byte(stdout), Stderr: []byte(stderr), ExitCode: exit}, nil)
	}
	answer("healthy", "ok log-dir: {logs}/healthy writable\nok errors: no rows since 2026-12-01T04:47:02Z\n", "", 0)
	answer("warn", "ok log-dir: x writable\nWARN errors: 3 lock-held rows — fix: rm x/.lock\n", "", 0)
	answer("failing", "FAIL lock: x/.lock held by dead pid 42 — fix: rm x/.lock\n", "", 0)
	answer("broke", "ok log-dir: x\n", "line one\nusage: doctor [--since T]\n", 2)
	answer("exit1", "", "", 1)
	answer("grammar", "ok log-dir: x writable\nchecking errors...\nWarn x: y\n", "debug\x1b[0m", 0)
	answer("silent", "", "", 0)
	answer("signal", "ok log-dir: x writable\n", "", -1)
	answer("long", strings.Repeat("x", 250)+"\n", "", 0)
	answer("badstamp", "ok log-dir: x writable\n", "", 0)
	answer("blank", "ok log-dir: x writable\n\nWARN errors: 1 row\n \t\n\n", "", 0)
	runner.Handle([]string{filepath.Join(root("hung"), "libexec", "doctor")},
		func(ctx context.Context, _ deps.RunCall) (deps.RunResult, error) {
			<-ctx.Done()
			return deps.RunResult{Stderr: []byte("still scanning\n"), ExitCode: -1}, ctx.Err()
		})
	fake := clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	previous := pluginDoctorTimer
	pluginDoctorTimer = fake
	t.Cleanup(func() { pluginDoctorTimer = previous })
	host := pluginDoctorHost{
		home: home, runner: runner, clock: fake,
		env: &paths.MapEnv{Values: map[string]string{
			"PATH": "/fake/bin", "PLUGIN_LOG_DIR": "/inherited", "TERM": "x", "TMPDIR": "/pfm/tmp",
			"CROSSCHAT_HOME": "/moved/crosschat",
		}},
	}
	var stdout bytes.Buffer
	tally := &doctorTally{}
	defer func() { t.Logf("pfm doctor plugin section:\n%s", stdout.String()) }()
	testwait.Drive(t, "every plugin doctor answered or was killed", fake, func() {
		printPluginDoctors(testwait.Context(t), &stdout, []string{store, account}, host, tally)
	})
	section := func(name, since string, lines ...string) string {
		out := "doctor: plugin " + name + " — " + root(name) + ", faults since " + since + "\n"
		for _, line := range lines {
			out += "doctor: plugin " + name + ": " + line + "\n"
		}
		return out
	}
	const window = "2026-11-30T12:00:00Z"
	want := section("badstamp", "2026-12-01T09:00:00Z", "ok log-dir: x writable") +
		section("blank", window, "ok log-dir: x writable", "WARN errors: 1 row") +
		section("broke", window, "FAIL doctor: broke (exit 2); stderr: line one | usage: doctor [--since T]") +
		section("exit1", window, "FAIL doctor: exited 1, which the contract does not allow; stderr empty") +
		section("failing", window, "FAIL lock: x/.lock held by dead pid 42 — fix: rm x/.lock") +
		section(
			"grammar",
			window,
			"ok log-dir: x writable",
			`FAIL doctor: 2 stdout line(s) outside the contract's grammar, first "checking errors..."; stderr: debug\x1b[0m`,
		) +
		section("healthy", "2026-12-01T07:00:00Z", "ok log-dir: {logs}/healthy writable",
			"ok errors: no rows since 2026-12-01T04:47:02Z") +
		section("hung", window, "FAIL doctor: killed after 30s without finishing; stderr: still scanning") +
		section("long", window, `FAIL doctor: 1 stdout line(s) outside the contract's grammar, first "`+
			strings.Repeat("x", 200)+`…"; stderr empty`) +
		section("missing", window, "WARN doctor: the plugin ships no doctor at "+
			filepath.Join(root("missing"), "libexec", "doctor")+", so the copy predates plugin doctors"+
			" — fix: claude plugin update missing@professor") +
		section("plain", window, "WARN doctor: "+filepath.Join(root("plain"), "libexec", "doctor")+
			" is not an executable file — fix: claude plugin update plain@professor") +
		section("signal", window, "FAIL doctor: "+filepath.Join(root("signal"), "libexec", "doctor")+
			" ended by a signal before it finished; stderr empty") +
		section("silent", window, "FAIL doctor: printed no check line; stderr empty") +
		section(
			"warn",
			"2026-12-01T10:00:00Z",
			"ok log-dir: x writable",
			"WARN errors: 3 lock-held rows — fix: rm x/.lock",
		)
	if got := stdout.String(); got != fill.Replace(want) || tally.warnings != 12 || tally.failures != 0 {
		t.Fatalf("output:\n%s\nwarnings %d, failures %d\nwant:\n%s\nwarnings 12, failures 0", got, tally.warnings,
			tally.failures, fill.Replace(want))
	}
	// A plugin's own FAIL never fails pfm doctor: the summary pfm update reads
	// is warnings alone, exit 1, never the rollback's failures.
	var summary bytes.Buffer
	tally.summarize(&summary)
	if summary.String() != "doctor: warnings=12\n" {
		t.Fatalf("summary = %q, want %q", summary.String(), "doctor: warnings=12\n")
	}
	var healthy []deps.RunCall
	for _, call := range runner.Calls() {
		if call.Argv[0] == filepath.Join(root("healthy"), "libexec", "doctor") {
			healthy = append(healthy, call)
		}
	}
	wantCall := []deps.RunCall{{
		Argv: []string{filepath.Join(root("healthy"), "libexec", "doctor"), "--since", "2026-12-01T07:00:00Z"},
		Opts: deps.RunOptions{
			Env: []string{
				"HOME=" + home,
				"CLAUDE_PLUGIN_ROOT=" + root("healthy"),
				"CLAUDE_CONFIG_DIR=" + store,
				"BIG=9007199254740992",
				"COUNT=3",
				"FLAG=false",
				"FRACTION=1.5",
				"MILLION=1000000",
				"PLUGIN_LOG_DIR=" + logs,
				"TMPDIR=/settings/tmp",
				"TOOL_BIN=/opt/tool",
				"PATH=/fake/bin",
				"CROSSCHAT_HOME=/moved/crosschat",
			},
			Dir: root("healthy"), ProcessGroup: true, WaitDelay: pluginDoctorWaitDelay,
			OutputLimit: pluginDoctorOutputLimit,
		},
	}}
	if !reflect.DeepEqual(healthy, wantCall) || len(runner.Calls()) != 12 {
		t.Fatalf("healthy calls = %#v (of %d calls)\nwant %#v (of 12)", healthy, len(runner.Calls()), wantCall)
	}
}

// A config dir whose settings.json does not parse is one failure naming it,
// and the other dir's plugins still run; no dir enabling a plugin prints nothing.
func TestPrintPluginDoctorsUnreadableSettings(t *testing.T) {
	home := t.TempDir()
	broken, empty := filepath.Join(home, "broken"), filepath.Join(home, "empty")
	writeTestFile(t, filepath.Join(broken, "settings.json"), `{"enabledPlugins":`)
	writeTestFile(t, filepath.Join(empty, "settings.json"), `{}`)
	var stdout bytes.Buffer
	tally := &doctorTally{}
	host := pluginDoctorHost{
		home: home, runner: &deps.FakeRunner{}, env: &paths.MapEnv{},
		clock: clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)),
	}
	printPluginDoctors(testwait.Context(t), &stdout, []string{broken, empty}, host, tally)
	want := "doctor: plugin_doctors could not list the plugins to check: parse " + filepath.Join(
		broken,
		"settings.json",
	) +
		": unexpected end of JSON input — repair the file named, then rerun pfm doctor\n"
	if got := stdout.String(); got != want || tally.failures != 1 || tally.warnings != 0 {
		t.Fatalf("output %q, failures %d, warnings %d\nwant %q, 1, 0", got, tally.failures, tally.warnings, want)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	writeFile(t, path, content)
}
