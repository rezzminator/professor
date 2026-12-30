package doctor

import (
	"bytes"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Each omp home has one row: ok for a current integration, else the command that puts it right.
func TestHerdrOMPDoctor(t *testing.T) {
	const binary, home = "/opt/herdr/bin/herdr", "/h/.omp/agent"
	const file = " (/h/.omp/agent/extensions/herdr-omp-agent-state.ts)"
	const fix = " — fix: env -u PI_CODING_AGENT_DIR PI_CONFIG_DIR='/h/.omp' herdr integration install omp\n"
	machines := []config.Config{
		{OMPAccounts: []config.OMPAccount{{ID: 1, Home: home}}},
		{OMPAccounts: []config.OMPAccount{{ID: 1, Home: home}}},
	}
	for _, tc := range []struct {
		name, binary, status, want string
		exit, warnings, failures   int
	}{
		{name: "current", binary: binary, status: "omp: current (v10)" + file, want: " ok omp: herdr integration current (v10)" + file + "\n"},
		{
			name: "missing", binary: binary, status: "omp: not installed" + file, failures: 1,
			want: " FAIL need=herdr omp integration checked=" + home + ` state="not installed` + file + `"` + fix,
		},
		{
			name: "outdated", binary: binary, status: "omp: outdated (v9 < v10)" + file, warnings: 1,
			want: " WARN need=current herdr omp integration checked=" + home + ` state="outdated (v9 < v10)` + file + `"` + fix,
		},
		{
			name: "a status that fails", binary: binary, exit: 7, warnings: 1,
			want: " WARN need=herdr omp integration checked=" + home +
				` error="run [\"/opt/herdr/bin/herdr\" \"integration\" \"status\"]: exit 7; stderr: \"\"" — fix: ` + herdrFixStatus + "\n",
		},
		{name: "no herdr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := &deps.FakeRunner{}
			runner.Script(
				[]string{binary, "integration", "status"},
				deps.RunResult{Stdout: []byte(tc.status), ExitCode: tc.exit},
				nil,
			)
			var stdout bytes.Buffer
			warnings, failures := printHerdrOMPHomes(t.Context(), &stdout,
				Dependencies{Runner: runner, Env: &paths.MapEnv{Values: map[string]string{}}}, tc.binary, machines)
			want := tc.want
			if want != "" {
				want = herdrIntegrationRow + want
			}
			if stdout.String() != want || warnings != tc.warnings || failures != tc.failures {
				t.Errorf("%d warnings, %d failures:\n%s\nwant %d, %d:\n%s",
					warnings, failures, stdout.String(), tc.warnings, tc.failures, want)
			}
		})
	}
}
