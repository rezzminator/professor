package costsink

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func fakeArm(port int, err error, calls *int) func(ArmOptions) (Armed, error) {
	return func(ArmOptions) (Armed, error) {
		*calls++
		return Armed{Port: port}, err
	}
}

func logText(t *testing.T, home string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".local", "state", "pfm", "log", "cost-sink.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

func count(environ []string, prefix string) int {
	n := 0
	for _, entry := range environ {
		if strings.HasPrefix(entry, prefix) {
			n++
		}
	}
	return n
}

func TestPrepareArmsACleanLaunchAndHandsClaudeThePortAndTheMarker(t *testing.T) {
	home, calls := t.TempDir(), 0
	base := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=" + t.TempDir(), "HOME=" + home}
	environ, state := Prepare(
		LaunchOptions{
			Environ: base,
			Home:    home,
			Self:    "/x/pfm",
			PID:     4242,
			Enabled: true,
			Arm:     fakeArm(43181, nil, &calls),
		},
	)
	if state != claudelaunch.CostLedgerOn || calls != 1 {
		t.Fatalf("state = %q after %d arms, want on after 1", state, calls)
	}
	for _, want := range claudelaunch.CostEnv(43181, 4242) {
		if !slices.Contains(environ, want) {
			t.Errorf("environ lacks %s", want)
		}
	}
	for _, kept := range base {
		if !slices.Contains(environ, kept) {
			t.Errorf("environ dropped %s", kept)
		}
	}
}

func TestPrepareKeepsTheUsersOwnTelemetryAndSaysWhy(t *testing.T) {
	configDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(configDir, "settings.json"),
		[]byte(`{"env":{"OTEL_METRICS_EXPORTER":"prometheus"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	for name, base := range map[string][]string{
		"process env":   {"CLAUDE_CONFIG_DIR=" + t.TempDir(), "CLAUDE_CODE_ENABLE_TELEMETRY=1"},
		"settings.json": {"CLAUDE_CONFIG_DIR=" + configDir},
	} {
		home, calls := t.TempDir(), 0
		environ, state := Prepare(
			LaunchOptions{
				Environ: base,
				Home:    home,
				Self:    "/x/pfm",
				PID:     1,
				Enabled: true,
				Arm:     fakeArm(1, nil, &calls),
			},
		)
		if state != claudelaunch.CostLedgerPreempted || calls != 0 {
			t.Errorf("%s: state = %q after %d arms, want preempted without arming", name, state, calls)
		}
		if !slices.Contains(environ, "PFM_COST_LEDGER=preempted") || count(environ, "OTEL_") != count(base, "OTEL_") {
			t.Errorf("%s: environ = %q, want the marker and the user's variables untouched", name, environ)
		}
		if got := logText(t, home); !strings.Contains(got, "pre-empted") {
			t.Errorf("%s: sink log = %q, want the reason", name, got)
		}
	}
}

// A chat started from inside a pfm chat inherits the parent's exports and marker: they are pfm's,
// so it is not pre-empted, and it arms its own sink rather than reusing one that dies with the parent.
func TestPrepareArmsANestedChatFreshInsteadOfPreemptingIt(t *testing.T) {
	home, calls := t.TempDir(), 0
	base := append([]string{"PATH=/bin"}, claudelaunch.CostEnv(40111, 99)...)
	environ, state := Prepare(
		LaunchOptions{
			Environ: base,
			Home:    home,
			Self:    "/x/pfm",
			PID:     7,
			Enabled: true,
			Arm:     fakeArm(50222, nil, &calls),
		},
	)
	if state != claudelaunch.CostLedgerOn || calls != 1 {
		t.Fatalf("state = %q after %d arms, want on after 1", state, calls)
	}
	if n := count(
		environ,
		"OTEL_EXPORTER_OTLP_ENDPOINT=",
	); n != 1 ||
		!slices.Contains(environ, "OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:50222") {
		t.Fatalf("environ = %q, want exactly one endpoint carrying the fresh port", environ)
	}
	if n := count(environ, "PFM_COST_LEDGER="); n != 1 {
		t.Fatalf("%d markers in %q", n, environ)
	}
}

// A chat launched through the cost launcher whose `claude` resolves to pfm's own launcher shim
// reaches Prepare a second time in the same process: the sink armed for this pid serves it.
func TestPrepareReusesTheSinkAlreadyArmedForThisProcess(t *testing.T) {
	home, calls := t.TempDir(), 0
	base := append([]string{"PATH=/bin"}, claudelaunch.CostEnv(40111, 7)...)
	environ, state := Prepare(LaunchOptions{
		Environ: base, Home: home, Self: "/x/pfm", PID: 7, Enabled: true, Arm: fakeArm(50222, nil, &calls),
	})
	if state != claudelaunch.CostLedgerOn || calls != 0 {
		t.Fatalf("state = %q after %d arms, want on with no second sink", state, calls)
	}
	if !slices.Equal(environ, base) {
		t.Fatalf("environ = %q, want the armed launch's own %q", environ, base)
	}
}

func TestKeptTable(t *testing.T) {
	armed := claudelaunch.CostEnv(40222, 77)
	host := append([]string{"HOME=/h"}, armed...)
	parent := append([]string{"HOME=/h", "PATH=/bin"}, claudelaunch.CostEnv(40111, 99)...)
	kept := append([]string{"HOME=/h", "PATH=/bin"}, armed...)
	for _, tc := range []struct {
		name          string
		environ, host []string
		want          []string
	}{
		{"a parent chat's ledger gives way to the host's", parent, host, kept},
		{"a recipe with no ledger gains the host's", []string{"HOME=/h", "PATH=/bin"}, host, kept},
		{
			"a marker an earlier start left off gives way",
			[]string{"HOME=/h", "PATH=/bin", "PFM_COST_LEDGER=off"},
			host,
			kept,
		},
		{"no ledger armed in the host", parent, []string{"HOME=/h"}, parent},
		{
			"a ledger armed for another process",
			parent,
			append([]string{"HOME=/h"}, claudelaunch.CostEnv(40222, 78)...),
			parent,
		},
		{
			"the user's own telemetry variable stays, to pre-empt",
			[]string{"PATH=/bin", "OTEL_SERVICE_NAME=mine"},
			host,
			[]string{"PATH=/bin", "OTEL_SERVICE_NAME=mine"},
		},
	} {
		if got := Kept(tc.environ, tc.host, 77); !slices.Equal(got, tc.want) {
			t.Errorf("%s: kept = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Off or pre-empted, a chat started from inside a pfm chat must not keep the parent's exports:
// they point at the parent's sink, which would ledger a launch marked as having none.
func TestPrepareDropsAParentChatsExportsWhenItArmsNothing(t *testing.T) {
	configDir := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(configDir, "settings.json"),
		[]byte(`{"env":{"OTEL_METRICS_EXPORTER":"prometheus"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	parent := append([]string{"PATH=/bin", "OTEL_SERVICE_NAME=mine"}, claudelaunch.CostEnv(40111, 99)...)
	for name, tc := range map[string]struct {
		environ []string
		enabled bool
		want    string
	}{
		"off":       {parent, false, claudelaunch.CostLedgerOff},
		"preempted": {append(slices.Clone(parent), "CLAUDE_CONFIG_DIR="+configDir), true, claudelaunch.CostLedgerPreempted},
	} {
		calls := 0
		environ, state := Prepare(LaunchOptions{
			Environ: tc.environ, Home: t.TempDir(), Self: "/x/pfm", PID: 7, Enabled: tc.enabled,
			Arm: fakeArm(50222, nil, &calls),
		})
		if state != tc.want || calls != 0 {
			t.Errorf("%s: state = %q after %d arms", name, state, calls)
		}
		for _, entry := range environ {
			if strings.HasPrefix(entry, "OTEL_EXPORTER_OTLP_ENDPOINT=") ||
				strings.HasPrefix(entry, "CLAUDE_CODE_ENABLE_TELEMETRY=") ||
				strings.HasPrefix(entry, "PFM_COST_LEDGER_PID=") {
				t.Errorf("%s: the parent's %s survived", name, entry)
			}
		}
		if !slices.Contains(environ, "OTEL_SERVICE_NAME=mine") || count(environ, "PFM_COST_LEDGER=") != 1 {
			t.Errorf("%s: environ = %q, want the user's own variable and one marker", name, environ)
		}
	}
}

func TestPrepareMarksAFailedSinkAndLogsTheCause(t *testing.T) {
	home, calls := t.TempDir(), 0
	environ, state := Prepare(LaunchOptions{
		Environ: []string{"PATH=/bin"}, Home: home, Self: "/x/pfm", PID: 9, Enabled: true,
		Arm: fakeArm(0, errors.New("listen tcp4 127.0.0.1:0: too many open files"), &calls),
	})
	if state != claudelaunch.CostLedgerFailed || !slices.Contains(environ, "PFM_COST_LEDGER=failed") ||
		count(environ, "OTEL_") != 0 {
		t.Fatalf("state = %q environ = %q, want failed, the marker and no exporter variables", state, environ)
	}
	if got := logText(t, home); !strings.Contains(got, "too many open files") {
		t.Fatalf("sink log = %q, want the cause", got)
	}
}

func TestPrepareDisabledLaunchesMarkedOffWithoutArming(t *testing.T) {
	home, calls := t.TempDir(), 0
	environ, state := Prepare(
		LaunchOptions{Environ: []string{"PATH=/bin"}, Home: home, Enabled: false, Arm: fakeArm(1, nil, &calls)},
	)
	if state != claudelaunch.CostLedgerOff || calls != 0 || !slices.Contains(environ, "PFM_COST_LEDGER=off") {
		t.Fatalf("state = %q, arms = %d, environ = %q", state, calls, environ)
	}
}

func TestPrepareNeverArmsWhenTheSettingsFileCannotBeRead(t *testing.T) {
	unparseable := filepath.Join(t.TempDir(), "unparseable")
	unreadable := filepath.Join(t.TempDir(), "unreadable")
	if err := os.MkdirAll(unparseable, 0o700); err != nil {
		t.Fatal(err)
	}
	content := `{"env": {"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"},}`
	if err := os.WriteFile(filepath.Join(unparseable, "settings.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	// A directory where the file should be cannot be read as a file, whatever the uid.
	if err := os.MkdirAll(filepath.Join(unreadable, "settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, configDir string
		env             []string
	}{
		{"unparseable", unparseable, nil},
		{"unreadable", unreadable, nil},
		// The launch's own telemetry pre-empts first; the broken file is still named in the log.
		{
			"unparseable beside the user's exporter", unparseable,
			[]string{"OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, calls := t.TempDir(), 0
			environ, state := Prepare(LaunchOptions{
				Environ: append([]string{"CLAUDE_CONFIG_DIR=" + c.configDir}, c.env...),
				Home:    home,
				PID:     3,
				Enabled: true,
				Arm:     fakeArm(4321, nil, &calls),
			})
			if state != claudelaunch.CostLedgerPreempted || calls != 0 {
				t.Fatalf("state = %q after %d arms, want preempted and no arm", state, calls)
			}
			if !slices.Contains(environ, "PFM_COST_LEDGER=preempted") {
				t.Fatalf("environ = %q, want the preempted marker", environ)
			}
			if got := logText(t, home); !strings.Contains(got, "settings.json") {
				t.Fatalf("sink log = %q, want the unreadable settings named", got)
			}
		})
	}
}

// A wrapped command that cannot be found ends the launch with exec's own
// not-found text and 127, before any ledger is decided.
func TestRunLaunchNamesACommandItCannotFind(t *testing.T) {
	previous := launchRunner
	launchRunner = &deps.FakeRunner{}
	t.Cleanup(func() { launchRunner = previous })
	var stderr strings.Builder
	code := RunLaunch([]string{"--", "nosuchbin"}, &stderr, &paths.MapEnv{})
	const want = "pfm internal cost-launch: find nosuchbin: exec: \"nosuchbin\": executable file not found in $PATH\n"
	if code != 127 || stderr.String() != want {
		t.Fatalf("RunLaunch = %d, stderr %q; want 127, %q", code, stderr.String(), want)
	}
}

// The cost launcher execs the real Claude through the engine account door; a pfm launcher shim is
// pfm, which passes the door at its own exec, so it execs as it is.
func TestRunLaunchExecsTheRealClaudeAsTheEngineAccount(t *testing.T) {
	shim := filepath.Join(t.TempDir(), "claude-shim")
	if err := testjail.WriteExecutableNeverRun(
		shim,
		[]byte("#!/bin/sh\nexec pfm internal claude-launch \"$@\"\n"),
		0o755,
	); err != nil {
		t.Fatal(err)
	}
	engine := filepath.Join(filepath.Dir(shim), "claude")
	if err := testjail.WriteExecutableNeverRun(engine, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &deps.FakeRunner{}
	runner.ScriptLookPath("claude", engine, nil)
	runner.ScriptLookPath("claude-shim", shim, nil)
	previousRunner, previousExec := launchRunner, launchExec
	launchRunner = runner
	t.Cleanup(func() { launchRunner, launchExec = previousRunner, previousExec })
	head := []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent"}
	for _, test := range []struct {
		name, command string
		asAccount     bool
		path          string
		head, tail    []string
	}{
		{"no engine account", "claude", false, engine, []string{engine}, []string{engine, "--resume", "s1"}},
		{"engine account", "claude", true, "/usr/bin/sudo", head, []string{engine, "--resume", "s1"}},
		{"launcher shim as the engine account", "claude-shim", true, shim, []string{shim}, []string{shim, "--resume", "s1"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				t.Cleanup(engineaccount.Use(&engineaccount.Pair{
					Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
					LaunchUID: os.Getuid(), Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
				}))
			}
			var gotPath string
			var gotArgv []string
			launchExec = func(path string, argv, _ []string) error {
				gotPath, gotArgv = path, argv
				return nil
			}
			var stderr strings.Builder
			if code := RunLaunch([]string{"--", test.command, "--resume", "s1"}, &stderr, &paths.MapEnv{}); code != 0 {
				t.Fatalf("RunLaunch = %d, stderr %q", code, stderr.String())
			}
			if gotPath != test.path || len(gotArgv) < len(test.tail) ||
				!slices.Equal(gotArgv[:len(test.head)], test.head) ||
				!slices.Equal(gotArgv[len(gotArgv)-len(test.tail):], test.tail) {
				t.Fatalf("exec = %q %q, want %q %q … %q", gotPath, gotArgv, test.path, test.head, test.tail)
			}
		})
	}
}
