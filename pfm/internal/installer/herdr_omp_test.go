package installer

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Herdr's omp integration is installed where it is missing, refreshed where it is outdated and left alone where it
// is current, always in the omp home itself: neither command sees the variable Herdr refuses to install under.
func TestInstallHerdrOMPIntegration(t *testing.T) {
	const home = "/h/.omp/agent"
	const file = " (/h/.omp/agent/extensions/herdr-omp-agent-state.ts)"
	const change = "  change  herdr omp integration in " + home +
		": env -u PI_CODING_AGENT_DIR PI_CONFIG_DIR='/h/.omp' herdr integration install omp"
	status, install := []string{
		fakeHerdrBinary,
		"integration",
		"status",
	}, []string{
		fakeHerdrBinary,
		"integration",
		"install",
		"omp",
	}
	for _, tc := range []struct {
		name    string
		mode    Mode
		state   string // what the status says after "omp: "
		noHerdr bool
		noOMP   bool
		exit    int // the install's
		rows    []string
		ran     [][]string
		fails   bool
	}{
		{name: "missing", mode: ModeApply, state: "not installed" + file, rows: []string{change}, ran: [][]string{status, install}},
		{name: "outdated", mode: ModeApply, state: "outdated (v9 < v10)" + file, rows: []string{change}, ran: [][]string{status, install}},
		{
			name: "current", mode: ModeApply, state: "current (v10)" + file, ran: [][]string{status},
			rows: []string{"  ok      herdr omp integration: current (v10)" + file},
		},
		{name: "dry run", mode: ModeDryRun, state: "not installed" + file, rows: []string{change}, ran: [][]string{status}},
		{
			name: "a state pfm does not know", mode: ModeApply, state: "disabled" + file, ran: [][]string{status},
			rows: []string{"  warn    herdr omp integration in " + home + `: left as it is, herdr says "disabled` + file + `"`},
		},
		{
			name: "an answer about another directory", mode: ModeApply, ran: [][]string{status}, fails: true,
			state: "current (v10) (/other/extensions/herdr-omp-agent-state.ts)",
			rows: []string{"  FAIL    herdr omp integration in " + home + ": herdr integration status answers for another directory than " +
				home + `/extensions: "current (v10) (/other/extensions/herdr-omp-agent-state.ts)"`},
		},
		{
			name: "a failed install", mode: ModeApply, state: "not installed" + file, exit: 1, fails: true,
			ran: [][]string{status, install},
			rows: []string{change, "  FAIL    herdr omp integration: " + strings.TrimPrefix(change, "  change  herdr omp integration in "+home+": ") +
				`: run ["` + fakeHerdrBinary + `" "integration" "install" "omp"]: exit 1; stderr: "refused"`},
		},
		{name: "no herdr", mode: ModeApply, noHerdr: true, rows: []string{"  skip    herdr omp integration: herdr absent"}},
		{name: "no omp", mode: ModeApply, noOMP: true, rows: []string{"  skip    herdr omp integration: no omp home in use"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PI_CODING_AGENT_DIR", "/another/agent")
			runner := &deps.FakeRunner{}
			if !tc.noHerdr {
				runner.ScriptLookPath("herdr", fakeHerdrBinary, nil)
			}
			runner.Script(status, deps.RunResult{
				Stdout: []byte("pi: not installed (/h/.pi)\nomp: " + tc.state + "\nclaude: current (v11) (/h/.cc)\n"),
			}, nil)
			runner.Script(install, deps.RunResult{ExitCode: tc.exit, Stderr: []byte("refused\n")}, nil)
			var output bytes.Buffer
			options := Options{
				Mode: tc.mode, Env: &paths.MapEnv{Values: map[string]string{}}, ProcessRunner: runner, Stdout: &output,
				OMPHomes: []string{filepath.FromSlash(home)},
			}
			if tc.noOMP {
				options.OMPHomes = nil
			}
			err := (&engine{apply: tc.mode == ModeApply, options: options}).wireHerdrOMPIntegration(t.Context())
			if got := strings.TrimRight(
				output.String(),
				"\n",
			); got != strings.Join(tc.rows, "\n") ||
				(err != nil) != tc.fails {
				t.Errorf("rows:\n%s\nerror %v; want\n%s\nan error %t", got, err, strings.Join(tc.rows, "\n"), tc.fails)
			}
			var ran [][]string
			for _, call := range runner.Calls() {
				ran = append(ran, call.Argv)
				if runEnv(call.Opts, "PI_CONFIG_DIR") != "/h/.omp" || runEnv(call.Opts, "PI_CODING_AGENT_DIR") != "" {
					t.Errorf("%q ran for PI_CONFIG_DIR %q, PI_CODING_AGENT_DIR %q", call.Argv,
						runEnv(call.Opts, "PI_CONFIG_DIR"), runEnv(call.Opts, "PI_CODING_AGENT_DIR"))
				}
			}
			if !slices.EqualFunc(ran, tc.ran, slices.Equal[[]string]) {
				t.Errorf("ran %q, want %q", ran, tc.ran)
			}
		})
	}
}
