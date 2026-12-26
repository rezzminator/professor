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
	"github.com/rezzminator/professor/pfm/internal/paths"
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

func settingsDir(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPrepare(t *testing.T) {
	const telemetry = `{"env":{"OTEL_METRICS_EXPORTER":"prometheus"}}`
	prometheus := "CLAUDE_CONFIG_DIR=" + settingsDir(t, telemetry)
	clean := "CLAUDE_CONFIG_DIR=" + t.TempDir()
	broken := "CLAUDE_CONFIG_DIR=" +
		settingsDir(t, `{"env": {"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"},}`)
	// A directory where the file should be cannot be read as a file, whatever the uid.
	unreadable := t.TempDir()
	if err := os.MkdirAll(filepath.Join(unreadable, "settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	const exporter = "OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318"
	parent := append([]string{"PATH=/bin", "OTEL_SERVICE_NAME=mine"}, claudelaunch.CostEnv(40111, 99)...)
	armed := append([]string{"PATH=/bin"}, claudelaunch.CostEnv(40111, 7)...)
	parentGone := []string{"OTEL_EXPORTER_OTLP_ENDPOINT=", "CLAUDE_CODE_ENABLE_TELEMETRY=", "PFM_COST_LEDGER_PID="}
	for _, tc := range []struct {
		name     string
		environ  []string
		disabled bool
		pid      int // 7 when zero
		armErr   error
		state    string
		arms     int
		has      []string // entries the environment holds
		gone     []string // prefixes no entry starts with
		once     []string // prefixes exactly one entry starts with
		log      string   // what the sink log names
	}{
		{
			name: "a clean launch gets the port and the marker", environ: []string{"PATH=/bin", clean}, pid: 4242,
			state: claudelaunch.CostLedgerOn, arms: 1,
			has: append([]string{"PATH=/bin", clean}, claudelaunch.CostEnv(43181, 4242)...),
		},
		{
			name:    "the user's telemetry variable pre-empts",
			environ: []string{"CLAUDE_CONFIG_DIR=" + t.TempDir(), "CLAUDE_CODE_ENABLE_TELEMETRY=1"},
			state:   claudelaunch.CostLedgerPreempted,
			has:     []string{"PFM_COST_LEDGER=preempted", "CLAUDE_CODE_ENABLE_TELEMETRY=1"},
			gone:    []string{"OTEL_"}, log: "pre-empted",
		},
		{
			name: "telemetry in settings.json pre-empts", environ: []string{prometheus},
			state: claudelaunch.CostLedgerPreempted, has: []string{"PFM_COST_LEDGER=preempted"},
			gone: []string{"OTEL_"}, log: "pre-empted",
		},
		// A chat started inside a pfm chat inherits the parent's exports and marker: they are pfm's,
		// so it arms its own sink rather than reusing one that dies with the parent.
		{
			name: "a nested chat arms fresh", environ: append([]string{"PATH=/bin"}, claudelaunch.CostEnv(40111, 99)...),
			state: claudelaunch.CostLedgerOn, arms: 1,
			has:  []string{"OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:43181"},
			once: []string{"OTEL_EXPORTER_OTLP_ENDPOINT=", "PFM_COST_LEDGER="},
		},
		// The launcher shim reaches Prepare a second time in one process: the armed sink serves it.
		{name: "the sink armed for this pid is reused", environ: armed, state: claudelaunch.CostLedgerOn, has: armed},
		// Off or pre-empted, the parent's exports would ledger a launch marked as having no sink.
		{
			name: "off drops a parent chat's exports", environ: parent, disabled: true,
			state: claudelaunch.CostLedgerOff, has: []string{"OTEL_SERVICE_NAME=mine"}, gone: parentGone,
			once: []string{"PFM_COST_LEDGER="},
		},
		{
			name: "pre-empted drops a parent chat's exports", environ: append(slices.Clone(parent), prometheus),
			state: claudelaunch.CostLedgerPreempted, has: []string{"OTEL_SERVICE_NAME=mine"}, gone: parentGone,
			once: []string{"PFM_COST_LEDGER="},
		},
		{
			name: "a sink that fails to arm", environ: []string{"PATH=/bin"}, arms: 1,
			armErr: errors.New("listen tcp4 127.0.0.1:0: too many open files"),
			state:  claudelaunch.CostLedgerFailed, has: []string{"PFM_COST_LEDGER=failed"}, gone: []string{"OTEL_"},
			log: "too many open files",
		},
		{
			name: "disabled", environ: []string{"PATH=/bin"}, disabled: true,
			state: claudelaunch.CostLedgerOff, has: []string{"PFM_COST_LEDGER=off"},
		},
		{
			name: "an unparseable settings file", environ: []string{broken},
			state: claudelaunch.CostLedgerPreempted, has: []string{"PFM_COST_LEDGER=preempted"}, log: "settings.json",
		},
		{
			name: "an unreadable settings file", environ: []string{"CLAUDE_CONFIG_DIR=" + unreadable},
			state: claudelaunch.CostLedgerPreempted, has: []string{"PFM_COST_LEDGER=preempted"}, log: "settings.json",
		},
		// The launch's own telemetry pre-empts first; the broken file is still named in the log.
		{
			name: "an unparseable settings file beside the user's exporter", environ: []string{broken, exporter},
			state: claudelaunch.CostLedgerPreempted, has: []string{"PFM_COST_LEDGER=preempted"}, log: "settings.json",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, calls := t.TempDir(), 0
			if tc.pid == 0 {
				tc.pid = 7
			}
			environ, state := Prepare(LaunchOptions{
				Environ: tc.environ, Home: home, Self: "/x/pfm", PID: tc.pid, Enabled: !tc.disabled,
				Arm: fakeArm(43181, tc.armErr, &calls),
			})
			if state != tc.state || calls != tc.arms {
				t.Fatalf("state = %q after %d arms, want %q after %d", state, calls, tc.state, tc.arms)
			}
			for _, want := range tc.has {
				if !slices.Contains(environ, want) {
					t.Errorf("environ = %q, lacks %s", environ, want)
				}
			}
			for _, prefix := range tc.gone {
				if count(environ, prefix) != 0 {
					t.Errorf("environ = %q, want no %s", environ, prefix)
				}
			}
			for _, prefix := range tc.once {
				if count(environ, prefix) != 1 {
					t.Errorf("environ = %q, want exactly one %s", environ, prefix)
				}
			}
			if tc.arms == 0 && tc.state == claudelaunch.CostLedgerOn && !slices.Equal(environ, tc.environ) {
				t.Errorf("environ = %q, want the armed launch's own %q", environ, tc.environ)
			}
			if got := logText(t, home); !strings.Contains(got, tc.log) {
				t.Errorf("sink log = %q, want %q named", got, tc.log)
			}
		})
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
