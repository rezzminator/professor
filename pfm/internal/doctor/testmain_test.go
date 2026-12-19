package doctor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	goRuntime "runtime"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/ask"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/diskspace"
	"github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/installer"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testjail/fakegit"
	"github.com/rezzminator/professor/pfm/internal/update"
)

const harnessPromptFixtureCaptured = "pfm jail fixture harness prompt\n"

type commandRuntime = config.Runtime

var harnessPromptModels = HarnessPromptModels

func expectedEngineCapabilities(id engine.ID, all []string) map[string]bool {
	if id == engine.OpenCode {
		return map[string]bool{"index": true, "matcher": true}
	}
	result := make(map[string]bool, len(all))
	for _, capability := range all {
		result[capability] = true
	}
	return result
}

func testDependencies() Dependencies {
	return Dependencies{ExpectedEngineCapabilities: expectedEngineCapabilities}
}

// runDoctor runs the doctor over healthyDoctorRunner; any other probe through
// the doctor's runner answers as an unscripted call, never as a process.
func runDoctor(args []string, stdout, stderr interface{ Write([]byte) (int, error) }, runtime config.Runtime) int {
	dependencies := testDependencies()
	dependencies.Runner = healthyDoctorRunner(runtime.Paths.Home)
	return Run(args, stdout, stderr, runtime, dependencies)
}

// healthyDoctorRunner is the FakeRunner holding the answers a healthy jail at
// home needs: python3, the stub kit, each staged plugin's doctor and every
// default agent tool, healthy in the first folder of the PATH a chat gets.
func healthyDoctorRunner(home string) *deps.FakeRunner {
	fake := &deps.FakeRunner{}
	scriptHealthyAgentTools(fake)
	testjail.ScriptStagedPluginDoctors(fake, installer.ClaudeStore(home), storePluginIDs())
	fake.ScriptLookPath("python3", tracerPython, nil)
	fake.Script([]string{tracerPython, "--version"}, deps.RunResult{Stdout: []byte("Python 3.12.1\n")}, nil)
	fake.Script([]string{tracerPython}, tracerUsage, nil)
	return fake
}

// childEnvValue is the value a launched child's environment holds for name; the
// last entry wins, as it does for a launched process.
func childEnvValue(env []string, name string) (string, bool) {
	value, found := "", false
	for _, entry := range env {
		if rest, ok := strings.CutPrefix(entry, name+"="); ok {
			value, found = rest, true
		}
	}
	return value, found
}

func stageModelHarnessPromptBaseline(
	t *testing.T,
	home string,
	model HarnessPromptModel,
	captured, name string,
) {
	t.Helper()
	testjail.StageHarnessPromptBaseline(t, home, model.Alias, model.Stem, captured, name)
}

func stageHarnessPromptBaseline(t *testing.T, home string) {
	t.Helper()
	for _, model := range HarnessPromptModels {
		stageModelHarnessPromptBaseline(t, home, model, harnessPromptFixtureCaptured, "harness-prompt-fixture.md")
	}
}

// doctorRows returns the lines of out that name needle, each newline-terminated.
func doctorRows(out, needle string) string {
	var rows strings.Builder
	for _, line := range strings.SplitAfter(out, "\n") {
		if strings.Contains(line, needle) {
			rows.WriteString(line)
		}
	}
	return rows.String()
}

// rooted writes each run-unique temp root as {root}, {root2}, … so output naming it compares exactly.
func rooted(s string, roots ...string) string {
	for i, root := range roots {
		token := "{root}"
		if i > 0 {
			token = fmt.Sprintf("{root%d}", i+1)
		}
		s = strings.ReplaceAll(s, root, token)
	}
	return s
}

func jailTest(t *testing.T) string {
	t.Helper()
	root := testjail.InstalledHome(t)
	dirs, files := storeLayout()
	testjail.StageAccountLinks(t, filepath.Join(root, "home"), filepath.Join(root, "home", ".cc", "1"), dirs, files)
	stageStorePlugins(t, filepath.Join(root, "home"))
	testjail.StageHerdrClaudeHook(t, filepath.Join(root, "home", ".cc", "1"))
	testjail.PinClaudeAsk(t, filepath.Join(root, "home"))
	return root
}

func registerTestEngines() {
	index.RegisterSource(engine.Claude, claudeengine.Source{})
	index.RegisterSource(engine.Codex, codexengine.Source{})
	index.RegisterSource(engine.OpenCode, opencodeengine.Source{})
	spawn.RegisterLauncher(engine.Claude, claudeengine.Launcher{})
	spawn.RegisterLauncher(engine.Codex, codexengine.Launcher{})
	gather.RegisterMatcher(engine.Claude, claudeengine.Matcher{})
	gather.RegisterMatcher(engine.Codex, codexengine.Matcher{})
	gather.RegisterMatcher(engine.OpenCode, opencodeengine.Matcher{})
	stats.RegisterUsageSource(engine.Claude, claudeengine.UsageSource{})
	stats.RegisterUsageSource(engine.Codex, codexengine.UsageSource{})
	action.RegisterPlanner(engine.Claude, claudeengine.HeadlessPlanner{})
	action.RegisterPlanner(engine.Codex, codexengine.HeadlessPlanner{})
	ask.RegisterRunner(engine.Claude, claudeengine.AskRunner{})
	ask.RegisterRunner(engine.Codex, codexengine.AskRunner{})
}

func TestMain(m *testing.M) {
	registerTestEngines()
	// The doctor reads a roomy volume, never the machine's real free space.
	diskspace.Of = func(string) (diskspace.Volume, error) {
		return diskspace.Volume{Free: 10 * diskspace.Floor, Total: 20 * diskspace.Floor, Device: 1}, nil
	}
	DaemonReachabilityOverride = func(config.Runtime) (mcpserv.DaemonStatus, error) {
		return mcpserv.DaemonStatus{}, fmt.Errorf("%w: jailed test never probes a live daemon", mcpserv.ErrDaemonAbsent)
	}
	PrePushGateProbeOverride = func(context.Context) PrePushGate { return PrePushGate{State: "outside-repository"} }
	// The jail reaches no user service manager: macOS always has launchctl,
	// whose real gui domain holds no plist in a jailed home.
	ScheduleTimerProbeOverride = func(context.Context, deps.Runner) ServiceManagerReport { return ServiceManagerReport{} }
	DependencyProbeOverride = func(_ context.Context, entries []deps.Entry, _ deps.ProbeOptions) []deps.Result {
		results := make([]deps.Result, 0, len(entries))
		for index := range entries {
			entry := entries[index]
			if !entry.AppliesTo(goRuntime.GOOS) {
				results = append(
					results,
					deps.Result{Entry: entry, State: deps.StateSkipped, Error: "not this platform"},
				)
				continue
			}
			results = append(results, deps.Result{
				Entry: entry, State: deps.StateOK,
				Path: "/test/bin/" + entry.Name, Version: entry.MinVersion,
			})
		}
		return results
	}
	installer.HookProbeOverride = func(string, config.Config) []installer.HookProbeResult { return nil }
	HarnessCaptureOverride = func(_ context.Context, _ string, _ config.Config, alias, _ string) (HarnessCapture, error) {
		prompt, err := testjail.ShippedHarnessPrompt(alias)
		return HarnessCapture{
			Prompt:        prompt,
			ResolvedModel: "claude-" + alias + "-5",
			CLIVersion:    "fixture",
		}, err
	}
	// The retired-name scan and the project ledger enumerate a project's files
	// through update's git seam; the fixture projects are no repositories, which
	// the git model answers as "not a git repository", the walk's trigger.
	update.StubRunnerForTest(&fakegit.Runner{})
	os.Exit(testjail.RunInJail(m))
}

type fourthSource struct{}

func (fourthSource) Sync(context.Context, *store.Store, []string, *index.Counters) error { return nil }

type fourthMatcher struct{}

func (fourthMatcher) IsCommand(argv []string, _ ...string) bool {
	return len(argv) != 0 && filepath.Base(argv[0]) == "zed"
}

func storeLayout() ([]string, map[string]string) {
	var names []string
	files := make(map[string]string)
	for _, entry := range installer.StoreEntries {
		if entry.Dir {
			names = append(names, entry.Name)
		} else {
			files[entry.Name] = entry.Seed
		}
	}
	return names, files
}

// storePluginIDs is every plugin id the default claude.plugins plans, a
// superset of what stageStorePlugins stages.
func storePluginIDs() []string {
	targets := installer.ClaudePluginTargets(installer.ClaudePluginBuild{Plugins: config.DefaultClaudePlugins()})
	ids := make([]string, 0, len(targets))
	for position := range targets {
		ids = append(ids, targets[position].ID)
	}
	return ids
}

func stageStorePlugins(t *testing.T, home string) {
	t.Helper()
	storeDir := installer.ClaudeStore(home)
	ids, err := installer.ClaudePluginsNotInstalled(
		t.TempDir(),
		installer.ClaudePluginTargets(installer.ClaudePluginBuild{Plugins: config.DefaultClaudePlugins()}),
	)
	if err != nil {
		t.Fatal(err)
	}
	testjail.StageClaudePlugins(t, storeDir, ids)
	testjail.StageTracetreeKit(t, storeDir, ids)
}

// scriptHealthyAgentTools answers every default agent tool from the first
// absolute folder of this process's PATH, the launch PATH a doctor run under a
// FakeRunner computes (its login shell answers nothing): each found, at its
// minimum version or 1.0, its probe exiting 0.
func scriptHealthyAgentTools(fake *deps.FakeRunner) {
	folder := ""
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(entry) {
			folder = entry
			break
		}
	}
	for _, tool := range config.DefaultAgentTools() {
		path := filepath.Join(folder, tool.Command)
		version := tool.MinVersion
		if version == "" {
			version = "1.0"
		}
		fake.ScriptLookPath(path, path, nil)
		fake.Script(
			append([]string{path}, tool.VersionArguments()...),
			deps.RunResult{Stdout: []byte(tool.Command + " " + version + "\n")},
			nil,
		)
		if len(tool.Probe) != 0 {
			fake.Script(append([]string{path}, tool.Probe...), deps.RunResult{}, nil)
		}
	}
}
