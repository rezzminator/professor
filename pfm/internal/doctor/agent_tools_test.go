package doctor

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Each agent tool is looked up on the chat's launch PATH, a login folder
// included, and reads ok with its version and path, or warns naming what
// agents lose and this platform's install line, honouring doctor.ignoreWarnings.
func TestCheckAgentToolsReportsEachToolOnTheLaunchPATH(t *testing.T) {
	const (
		launchPATH = "/usr/bin:/chat/login/bin"
		login      = "/chat/login/bin"
		configPath = "/cfg/pfm.config.json"
		hint       = ` · don't want this? add "agent-tool" to doctor.ignoreWarnings in ` + configPath + "\n"
	)
	rg := config.AgentTool{
		Command: "rg",
		Breaks:  "searches",
		Install: map[string]string{"darwin": "brew install ripgrep"},
	}
	python := config.AgentTool{
		Command: "python3", Breaks: "YAML helpers", MinVersion: "3.10", Probe: []string{"-I", "-c", "import yaml"},
		Install: map[string]string{"darwin": "brew install python pyyaml", "linux": "sudo apt install python3-yaml"},
	}
	pythonVersion := func(version string) func(*deps.FakeRunner) {
		return func(runner *deps.FakeRunner) {
			runner.ScriptLookPath(login+"/python3", login+"/python3", nil)
			runner.Script(
				[]string{login + "/python3", "--version"},
				deps.RunResult{Stdout: []byte("Python " + version + "\n")},
				nil,
			)
		}
	}
	yaml := func(exit int) func(*deps.FakeRunner) {
		return func(runner *deps.FakeRunner) {
			runner.Script([]string{login + "/python3", "-I", "-c", "import yaml"}, deps.RunResult{
				ExitCode: exit,
				Stderr:   []byte("Traceback (most recent call last):\nModuleNotFoundError: No module named 'yaml'\n"),
			}, nil)
		}
	}
	header := "doctor: agent-tools checked on a chat's launch PATH (2 folders, 1 from the login shell)\n"
	for _, test := range []struct {
		name    string
		hangs   bool // the case is about the probe's bound, so it reads that bound as written
		tools   []config.AgentTool
		script  []func(*deps.FakeRunner)
		goos    string
		ignored bool
		want    string
		count   int
	}{
		{
			name:  "found in a login folder with its version",
			tools: []config.AgentTool{rg},
			script: []func(*deps.FakeRunner){func(runner *deps.FakeRunner) {
				runner.ScriptLookPath(login+"/rg", login+"/rg", nil)
				runner.Script([]string{login + "/rg", "--version"}, deps.RunResult{Stdout: []byte("ripgrep 14.1.0 (rev e50df40a19)\n")}, nil)
			}},
			goos: "darwin",
			want: header + "doctor: agent-tool rg ok 14.1.0 /chat/login/bin/rg\n",
		},
		{
			name:  "missing prints this platform's install line",
			tools: []config.AgentTool{rg},
			goos:  "darwin",
			want: header + "doctor: agent-tool rg WARN missing on a chat's PATH — breaks searches — install: brew install ripgrep" +
				hint,
			count: 1,
		},
		{
			name:  "missing with no install line for this platform",
			tools: []config.AgentTool{rg},
			goos:  "linux",
			want: header + "doctor: agent-tool rg WARN missing on a chat's PATH — breaks searches — no linux install line in" +
				" doctor.agentTools" + hint,
			count: 1,
		},
		{
			name:    "ignored",
			tools:   []config.AgentTool{rg},
			goos:    "darwin",
			ignored: true,
			want: header + "doctor: agent-tool rg WARN missing on a chat's PATH — breaks searches IGNORED" +
				" (doctor.ignoreWarnings)\n",
		},
		{
			name:   "below the minimum version",
			tools:  []config.AgentTool{python},
			script: []func(*deps.FakeRunner){pythonVersion("3.9.6")},
			goos:   "darwin",
			want: header + "doctor: agent-tool python3 WARN /chat/login/bin/python3 broken: version 3.9.6 is below minimum" +
				" 3.10 — breaks YAML helpers — install: brew install python pyyaml" + hint,
			count: 1,
		},
		{
			name:   "at the minimum version its probe fails",
			tools:  []config.AgentTool{python},
			script: []func(*deps.FakeRunner){pythonVersion("3.10"), yaml(1)},
			goos:   "linux",
			want: header + "doctor: agent-tool python3 WARN /chat/login/bin/python3 3.10 probe \"-I -c import yaml\" exited 1:" +
				" ModuleNotFoundError: No module named 'yaml' — breaks YAML helpers — install: sudo apt install python3-yaml" +
				hint,
			count: 1,
		},
		{
			name:  "its probe outlives its bound",
			hangs: true,
			tools: []config.AgentTool{python},
			script: []func(*deps.FakeRunner){pythonVersion("3.12.1"), func(runner *deps.FakeRunner) {
				runner.Handle([]string{login + "/python3", "-I", "-c", "import yaml"},
					func(ctx context.Context, _ deps.RunCall) (deps.RunResult, error) {
						<-ctx.Done()
						return deps.RunResult{ExitCode: -1}, nil
					})
			}},
			goos: "linux",
			want: header + "doctor: agent-tool python3 WARN /chat/login/bin/python3 3.12.1 probe \"-I -c import yaml\" did not" +
				" finish: context deadline exceeded — breaks YAML helpers — install: sudo apt install python3-yaml" + hint,
			count: 1,
		},
		{
			name:   "its probe passes",
			tools:  []config.AgentTool{python},
			script: []func(*deps.FakeRunner){pythonVersion("3.12.1"), yaml(0)},
			goos:   "linux",
			want:   header + "doctor: agent-tool python3 ok 3.12.1 /chat/login/bin/python3\n",
		},
		{
			name:  "a version it cannot read",
			tools: []config.AgentTool{rg},
			script: []func(*deps.FakeRunner){func(runner *deps.FakeRunner) {
				runner.ScriptLookPath("/usr/bin/rg", "/usr/bin/rg", nil)
				runner.Script([]string{"/usr/bin/rg", "--version"}, deps.RunResult{Stdout: []byte("ripgrep\n")}, nil)
			}},
			goos: "darwin",
			want: header + "doctor: agent-tool rg WARN /usr/bin/rg broken: no version in \"ripgrep\" — breaks searches —" +
				" install: brew install ripgrep" + hint,
			count: 1,
		},
		{
			name: "none configured",
			goos: "darwin",
			want: header + "doctor: agent-tools none configured (doctor.agentTools is empty)\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.hangs {
				testwait.ExactBounds(t)
			}
			agentToolProbeTimeout = 50 * time.Millisecond
			t.Cleanup(func() { agentToolProbeTimeout = deps.ProbeTimeout })
			runner := &deps.FakeRunner{}
			for _, script := range test.script {
				script(runner)
			}
			filter := warningFilter{ignored: map[warningID]bool{warnAgentTool: test.ignored}, configPath: configPath}
			var stdout bytes.Buffer
			count := checkAgentTools(
				context.Background(), &stdout, filter, test.tools, launchPATH, []string{login}, test.goos, runner,
			)
			if got := stdout.String(); got != test.want || count != test.count {
				t.Fatalf("output = %q (%d warnings)\nwant     %q (%d warnings)", got, count, test.want, test.count)
			}
		})
	}
}
