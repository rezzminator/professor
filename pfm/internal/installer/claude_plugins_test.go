package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// testPlugin is a row of the default list the install tests ensure: its Name,
// the marketplace Source a release build adds and its ID.
type testPlugin struct{ Name, Source, ID string }

// testPlugins is claude.plugins' default as these tests spell it out.
var testPlugins = []testPlugin{
	{Name: "cache-live-control", Source: "rezzminator/professor", ID: "cache-live-control@professor"},
	{Name: "handoff-compaction", Source: "rezzminator/professor", ID: "handoff-compaction@professor"},
	{Name: "thinking-harder", Source: "rezzminator/professor", ID: "thinking-harder@professor"},
	{Name: "god-speed", Source: "rezzminator/professor", ID: "god-speed@professor"},
	{Name: "engine-sync", Source: "rezzminator/professor", ID: "engine-sync@professor"},
	{Name: "flights", Source: "rezzminator/professor", ID: "flights@professor"},
	{Name: "crosschat", Source: "rezzminator/professor", ID: "crosschat@professor"},
	{Name: "professor", Source: "rezzminator/professor", ID: "professor@professor"},
}

// testRetiredPlugins is the retired lists' claudePlugins these tests install
// with: invented ids once ours, keyed by their successor's bare name.
var testRetiredPlugins = map[string][]string{
	"thinking-harder": {
		"old-effort@old-effort",
		"old-effort@old-effort-dev",
		"old-effort@professor",
		"thinking-harder@old-market",
	},
	"handoff-compaction": {"old-compact@old-compact", "old-compact@old-compact-dev", "old-compact@professor"},
}

// pluginCall is one argv the fake runner saw, with the account it ran for.
type pluginCall struct {
	argv      string
	configDir string
}

// pluginRunner records every Run and answers from fail, keyed by
// "<CLAUDE_CONFIG_DIR> <argv[1:]>". Start is never reached by this step.
type pluginRunner struct {
	deps.Runner
	calls []pluginCall
	envs  [][]string
	// dirs is each Run's working directory, "" for the caller's own.
	dirs  []string
	fail  map[string]string
	onRun func(configDir, argv string)
}

func (runner *pluginRunner) Run(_ context.Context, argv []string, options deps.RunOptions) (deps.RunResult, error) {
	// A whole install also drives the engine-sync binary through this process
	// runner; that is no claude command, so the ledger never sees it.
	if filepath.Base(argv[0]) == "engine-sync" && len(argv) > 1 {
		if argv[1] == "version" {
			return deps.RunResult{Stdout: []byte("engine-sync 99.0.0\n")}, nil
		}
		return deps.RunResult{Stdout: []byte(`{"ok":true,"events":[],"error":""}`)}, nil
	}
	configDir := ""
	for _, entry := range options.Env {
		if value, ok := strings.CutPrefix(entry, claudeConfigDirEnv+"="); ok {
			configDir = value
		}
	}
	joined := strings.Join(argv[1:], " ")
	runner.calls = append(runner.calls, pluginCall{argv: joined, configDir: configDir})
	runner.envs = append(runner.envs, options.Env)
	runner.dirs = append(runner.dirs, options.Dir)
	if runner.onRun != nil {
		runner.onRun(configDir, joined)
	}
	if stderr, failed := runner.fail[configDir+" "+joined]; failed {
		return deps.RunResult{ExitCode: 1, Stderr: []byte(stderr)}, nil
	}
	return deps.RunResult{}, nil
}

func (*pluginRunner) LookPath(name string) (string, error) {
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func allIDs() []string {
	ids := []string{}
	for _, p := range testPlugins {
		ids = append(ids, p.ID)
	}
	return ids
}

func pluginFixture(t *testing.T) (home, binary, first, second string) {
	t.Helper()
	home = t.TempDir()
	binary = filepath.Join(t.TempDir(), "claude-real")
	writeExecutable(t, binary)
	first = filepath.Join(home, ".cc", "1")
	second = filepath.Join(home, ".cc", "2")
	for _, dir := range []string{filepath.Join(home, ".claude"), first, second} {
		makeDirs(t, dir)
	}
	return home, binary, first, second
}

func pluginEngine(home, binary, first, second string, runner deps.Runner, out *bytes.Buffer, apply bool) *engine {
	return &engine{options: Options{
		Home:             home,
		ConfigDir:        filepath.Join(home, ".claude"),
		PrimaryConfigDir: first,
		ClaudeAccounts:   []pfmconfig.Account{{ID: 1, ConfigDir: first}, {ID: 2, ConfigDir: second}},
		ClaudeBinary:     binary,
		ClaudePlugins:    pfmconfig.DefaultClaudePlugins(),
		ProcessRunner:    runner,
		Stdout:           out,
		retired:          &retired.Lists{ClaudePlugins: testRetiredPlugins},
	}, apply: apply}
}

// Running claude in the store would write account identity into it.
func TestEnsureClaudePluginsRunsOnceThroughPrimaryOrSkipsTheStore(t *testing.T) {
	for _, roster := range []bool{false, true} {
		t.Run(fmt.Sprint(roster), func(t *testing.T) {
			home, binary, first, account := pluginFixture(t)
			runner := &pluginRunner{}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, account, runner, &out, true)
			inst.options.PrimaryConfigDir = account
			if !roster {
				inst.options.ClaudeAccounts, inst.options.PrimaryConfigDir = nil, ""
			}
			mustEnsure(t, inst)
			if !roster {
				store := inst.options.ConfigDir
				want := "  skip    claude plugins: not run — no account roster, so the only config dir is the Claude store " +
					store + ", where a claude process writes account identity; add an account to pfm.config.json and rerun pfm install --yes\n"
				if out.String() != want || len(runner.calls) != 0 {
					t.Fatalf("got %q calls=%v, want only %q", out.String(), runner.calls, want)
				}
				return
			}
			var want []pluginCall
			for _, p := range testPlugins {
				want = append(
					want,
					pluginCall{"plugin marketplace add " + p.Source, account},
					pluginCall{"plugin install " + p.ID + " -y", account},
				)
			}
			if fmt.Sprint(runner.calls) != fmt.Sprint(want) {
				t.Fatalf("calls=%v want %v", runner.calls, want)
			}
			for _, p := range testPlugins {
				line := "  change  run CLAUDE_CONFIG_DIR=" + account + " " + binary + " plugin marketplace add " + p.Source + " && " + binary + " plugin install " + p.ID + " -y\n"
				wantIn(t, out.String(), line)
			}
		})
	}
}

// With no primary dir the store fallback is refused, as a launch refuses it.
func TestClaudePluginStepRefusesTheStoreOnARosterHost(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	t.Setenv(paths.EnvHome, home)
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.PrimaryConfigDir = ""
	store := inst.options.ConfigDir
	err := inst.ensureClaudePlugins(context.Background())
	refusal := "claude plugins in " + store + ": " + store + " resolves to the Claude store — run pfm doctor"
	if err == nil || err.Error() != refusal {
		t.Fatalf("err=%v, want %q\n%s", err, refusal, out.String())
	}
	if len(runner.calls) != 0 {
		t.Fatalf("ran %v with the store as config dir\n%s", runner.calls, out.String())
	}
	if want := "  FAIL    " + refusal + "\n"; out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}
}

// --config-dir naming the store, directly or by symlink, is refused too.
func TestClaudePluginStepRefusesAConfigDirStoreOnARosterHost(t *testing.T) {
	for _, spelling := range []string{"store", "symlink"} {
		t.Run(spelling, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			t.Setenv(paths.EnvHome, home)
			runner := &pluginRunner{}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.options.ClaudeAccounts, inst.options.PrimaryConfigDir = nil, ""
			inst.options.ClaudeRosterHost = true
			dir := inst.options.ConfigDir
			if spelling == "symlink" {
				dir = filepath.Join(t.TempDir(), "claude-link")
				must(t, os.Symlink(inst.options.ConfigDir, dir))
				inst.options.ConfigDir = dir
			}
			err := inst.ensureClaudePlugins(context.Background())
			if err == nil || !strings.Contains(err.Error(), dir+" resolves to the Claude store") {
				t.Fatalf("err=%v, want the store refusal\n%s", err, out.String())
			}
			if len(runner.calls) != 0 {
				t.Fatalf("ran %v with the store as config dir\n%s", runner.calls, out.String())
			}
			wantIn(t, out.String(), "  FAIL    claude plugins in "+dir+": ")
		})
	}
}

// TestClaudePluginCommandDropsTheLoginDefaultSentinel: the child runs on the
// dir pfm chose, so the login default's sentinel never rides along with it.
func TestClaudePluginCommandDropsTheLoginDefaultSentinel(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	t.Setenv(claudelaunch.ConfigDirDefaultEnv, first)
	runner := &pluginRunner{}
	var out bytes.Buffer
	if err := pluginEngine(home, binary, first, second, runner, &out, true).ensureClaudePlugins(
		context.Background(),
	); err != nil {
		t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
	}
	if len(runner.envs) == 0 {
		t.Fatalf("no plugin command ran\n%s", out.String())
	}
	for index, environment := range runner.envs {
		values := map[string]string{}
		for _, entry := range environment {
			key, value, _ := strings.Cut(entry, "=")
			values[key] = value
		}
		if got, carried := values[claudelaunch.ConfigDirDefaultEnv]; carried ||
			values["CLAUDE_CONFIG_DIR"] != runner.calls[index].configDir {
			t.Fatalf("command %v: %s carried=%v (%q), CLAUDE_CONFIG_DIR=%q, want no sentinel and %q",
				runner.calls[index], claudelaunch.ConfigDirDefaultEnv, carried, got,
				values["CLAUDE_CONFIG_DIR"], runner.calls[index].configDir)
		}
	}
}

func TestEnsureClaudePluginsSkipsAnAlreadyEnabledPlugin(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	enabled := `{"enabledPlugins":{"cache-live-control@professor":true,` +
		`"handoff-compaction@professor":true,"thinking-harder@professor":true,"god-speed@professor":true,` +
		`"engine-sync@professor":true,"flights@professor":true,"crosschat@professor":true,"professor@professor":true}}`
	writeFixture(t, filepath.Join(first, "settings.json"), enabled)
	writeInstalledPlugins(t, first, allIDs()...)
	listed := map[string]string{}
	for _, p := range testPlugins {
		listed[p.Name] = `"./plugins/` + p.Name + `"`
	}
	writeReleaseMarketplace(t, home, first, checkoutVersion, listed)
	runner := &pluginRunner{}
	var out bytes.Buffer
	installer := pluginEngine(home, binary, first, second, runner, &out, true)
	mustEnsure(t, installer)
	wantOK := "ok      claude plugin handoff-compaction@professor installed and enabled in " + first
	wantIn(t, out.String(), wantOK)
	// Every plugin is at its marketplace's version: the refresh alone runs.
	if got, want := pluginArgvs(runner), []string{"plugin marketplace update professor"}; !slices.Equal(got, want) {
		t.Fatalf("present plugins ran %q, want %q", got, want)
	}
	for _, p := range testPlugins {
		line := "  ok      claude plugin " + p.ID + " installed and enabled in " + first + "\n"
		if strings.Count(out.String(), line) != 1 {
			t.Fatalf("missing once %q: %s", line, out.String())
		}
	}
}

// writeInstalledPlugins records user installs as claude does; a professor id gets its checkout's files.
func writeInstalledPlugins(t *testing.T, dir string, ids ...string) {
	t.Helper()
	plugins := map[string]any{}
	for _, id := range ids {
		installPath := filepath.Join(dir, "plugins", "cache", id)
		makeDirs(t, installPath)
		if name, marketplace, _ := strings.Cut(id, "@"); marketplace == pfmconfig.ProfessorMarketplace {
			writePluginFiles(t, installPath, name)
		}
		plugins[id] = []any{map[string]any{"scope": "user", "installPath": installPath, "version": checkoutVersion}}
	}
	writeJSONFile(
		t,
		filepath.Join(dir, "plugins", "installed_plugins.json"),
		map[string]any{"version": 2, "plugins": plugins},
	)
}

// writeKnownMarketplaces records the marketplaces Claude Code knows in dir, the way
// `claude plugin marketplace add` leaves plugins/known_marketplaces.json.
func writeKnownMarketplaces(t *testing.T, dir string, names ...string) {
	t.Helper()
	known := map[string]any{}
	for _, name := range names {
		known[name] = map[string]any{"source": map[string]any{"source": "github", "repo": "o/" + name}}
	}
	writeJSONFile(t, filepath.Join(dir, "plugins", "known_marketplaces.json"), known)
}

// pluginArgvs lists the argv of every command the fake runner saw, in order.
func pluginArgvs(runner *pluginRunner) []string {
	argvs := make([]string, 0, len(runner.calls))
	for _, call := range runner.calls {
		argvs = append(argvs, call.argv)
	}
	return argvs
}

// The marketplace add runs only for a marketplace Claude Code does not know.
func TestEnsureClaudePluginsInstallsTheListedPlugins(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	writeKnownMarketplaces(t, first, "claude-plugins-official")
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{
		{ID: "thinking-harder"},
		{ID: "typesafe@typesafe-ai", Source: "typesafe-ai/skills"},
		{ID: "clangd-lsp@claude-plugins-official"},
		{ID: "odd@odd-market", Source: "o/r;x"},
	}
	mustEnsure(t, inst)
	want := []string{
		"plugin marketplace add rezzminator/professor",
		"plugin install thinking-harder@professor -y",
		"plugin marketplace add typesafe-ai/skills",
		"plugin install typesafe@typesafe-ai -y",
		"plugin marketplace update claude-plugins-official",
		"plugin install clangd-lsp@claude-plugins-official -y",
		"plugin marketplace add o/r;x",
		"plugin install odd@odd-market -y",
	}
	if got := pluginArgvs(runner); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands\n got %q\nwant %q\n%s", got, want, out.String())
	}
	// The change line is a shell line a person may paste: a source that is not one plain word is quoted.
	wantIn(t, out.String(),
		"  change  run CLAUDE_CONFIG_DIR="+first+" "+binary+" plugin marketplace add typesafe-ai/skills && ",
		"  change  run CLAUDE_CONFIG_DIR="+first+" "+binary+" plugin marketplace add 'o/r;x' && ",
	)
}

// An unreadable marketplace record fails only the plugins that need it.
func TestEnsureClaudePluginsUnreadableMarketplaceRecordFailsOnlyItsPlugins(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	known := filepath.Join(first, "plugins", "known_marketplaces.json")
	writeFixture(t, known, "{")
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "typesafe@typesafe-ai"}, {ID: "thinking-harder"}}
	err := inst.ensureClaudePlugins(context.Background())
	want := "claude plugin typesafe@typesafe-ai in " + first + ": marketplace record unreadable, state unknown: parse " +
		known + ": unexpected end of JSON input"
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v\nwant %s\n%s", err, want, out.String())
	}
	// The unreadable record cannot say the professor marketplace is unknown, so it is refreshed.
	wantCommands := []string{
		"plugin marketplace update professor",
		"plugin marketplace add rezzminator/professor",
		"plugin install thinking-harder@professor -y",
	}
	if got := pluginArgvs(runner); !reflect.DeepEqual(got, wantCommands) {
		t.Fatalf("commands\n got %q\nwant %q\n%s", got, wantCommands, out.String())
	}
}

// An unknown marketplace with no source fails that plugin alone.
func TestEnsureClaudePluginsReportsAPluginItCannotInstall(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	writeKnownMarketplaces(t, first, "some-other")
	writeFixture(t, filepath.Join(first, "settings.json"), `{"enabledPlugins":{"installed@gone-market":true}}`)
	writeInstalledPlugins(t, first, "installed@gone-market")
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{
		{ID: "typesafe@typesafe-ai"}, {ID: "thinking-harder"}, {ID: "installed@gone-market"},
	}
	err := inst.ensureClaudePlugins(context.Background())
	want := "claude plugin typesafe@typesafe-ai in " + first + ": marketplace typesafe-ai is not known to Claude Code" +
		" and its claude.plugins entry has no source — " + ClaudePluginUnresolvedFix
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v\nwant %s\n%s", err, want, out.String())
	}
	wantCommands := []string{
		"plugin marketplace add rezzminator/professor",
		"plugin install thinking-harder@professor -y",
	}
	if got := pluginArgvs(runner); !reflect.DeepEqual(got, wantCommands) {
		t.Fatalf("commands\n got %q\nwant %q\n%s", got, wantCommands, out.String())
	}
	wantIn(t, out.String(), "FAIL    claude plugin typesafe@typesafe-ai in "+first)
}

// TestEnsureClaudePluginsLeavesUnlistedPluginsUntouched: only the listed plugins are installed and
// enabled; every other enabledPlugins entry and its pluginConfigs keep their value.
func TestEnsureClaudePluginsLeavesUnlistedPluginsUntouched(t *testing.T) {
	root := t.TempDir()
	inst, runner, _, home, first := alphaPluginEngine(t, root)
	for _, p := range testPlugins {
		writePluginCheckout(t, root, p.Name)
	}
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}}
	simulateClaude(t, runner)
	writeFixture(t, filepath.Join(first, "settings.json"), `{"enabledPlugins":{`+
		`"cache-live-control@cache-live-control":true,"cache-live-control@cache-live-control-dev":true,`+
		`"swift-lsp@claude-plugins-official":true,"callmeter@callmeter":false},`+
		`"pluginConfigs":{"cache-live-control@cache-live-control":{"options":{"keep":1}}}}`)
	mustEnsure(t, inst)
	var got struct {
		Enabled map[string]any `json:"enabledPlugins"`
		Configs map[string]any `json:"pluginConfigs"`
	}
	must(t, json.Unmarshal([]byte(readFixture(t, filepath.Join(first, "settings.json"))), &got))
	wantEnabled := map[string]any{
		"cache-live-control@cache-live-control":     true,
		"cache-live-control@cache-live-control-dev": true,
		"swift-lsp@claude-plugins-official":         true,
		"callmeter@callmeter":                       false,
		"thinking-harder@professor":                 true,
	}
	wantConfigs := map[string]any{
		"cache-live-control@cache-live-control": map[string]any{"options": map[string]any{"keep": float64(1)}},
	}
	if !reflect.DeepEqual(got.Enabled, wantEnabled) || !reflect.DeepEqual(got.Configs, wantConfigs) {
		t.Fatalf(
			"settings enabledPlugins=%v pluginConfigs=%v\nwant %v %v",
			got.Enabled,
			got.Configs,
			wantEnabled,
			wantConfigs,
		)
	}
	for _, argv := range pluginArgvs(runner) {
		if !strings.Contains(argv, "thinking-harder") &&
			argv != "plugin marketplace add "+ProfessorDevMarketplace(home) {
			t.Fatalf("a command touched an unlisted plugin: %q", argv)
		}
	}
}

func TestEnsureClaudePluginsInstallsWhereEnabledButNotInstalled(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	enabled := `{"enabledPlugins":{"cache-live-control@professor":true,` +
		`"handoff-compaction@professor":true,"thinking-harder@professor":true,"god-speed@professor":true,` +
		`"engine-sync@professor":true,"flights@professor":true,"crosschat@professor":true,"professor@professor":true}}`
	writeFixture(t, filepath.Join(first, "settings.json"), enabled)
	writeFixture(t, filepath.Join(second, "settings.json"), enabled)
	writeInstalledPlugins(t, first, allIDs()...)
	runner := &pluginRunner{}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.PrimaryConfigDir = second
	mustEnsure(t, inst)
	installs := 0
	for _, call := range runner.calls {
		if call.configDir == first {
			t.Fatalf("the installed account ran %v\n%s", call, out.String())
		}
		if strings.HasPrefix(call.argv, "plugin install ") {
			installs++
		}
	}
	if installs != len(testPlugins) {
		t.Fatalf(
			"installs in the uninstalled account=%d, want %d; calls=%v",
			installs,
			len(testPlugins),
			runner.calls,
		)
	}
}

func TestClaudePluginsNotInstalledReadsTheAccountRecord(t *testing.T) {
	all := allIDs()
	for _, test := range []struct {
		name    string
		prepare func(t *testing.T, dir string)
		want    []string
		wantErr bool
	}{
		{name: "no record file", prepare: func(*testing.T, string) {}, want: all},
		{name: "all installed", prepare: func(t *testing.T, dir string) {
			writeInstalledPlugins(t, dir, all...)
		}, want: nil},
		{name: "install path gone", prepare: func(t *testing.T, dir string) {
			writeInstalledPlugins(t, dir, all...)
			must(t, os.RemoveAll(filepath.Join(dir, "plugins", "cache", all[1])))
		}, want: all[1:2]},
		{name: "malformed record", prepare: func(t *testing.T, dir string) {
			writeFixture(t, filepath.Join(dir, "plugins", "installed_plugins.json"), "{")
		}, wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			test.prepare(t, dir)
			got, err := ClaudePluginsNotInstalled(
				dir,
				ClaudePluginTargets(ClaudePluginBuild{Plugins: pfmconfig.DefaultClaudePlugins()}),
			)
			if test.wantErr != (err != nil) {
				t.Fatalf("err=%v, wantErr=%t", err, test.wantErr)
			}
			if strings.Join(got, ",") != strings.Join(test.want, ",") {
				t.Fatalf("not installed=%v, want %v", got, test.want)
			}
		})
	}
}

func TestEnsureClaudePluginsFailureNamesThePluginAndOthersContinue(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	runner := &pluginRunner{fail: map[string]string{
		first + " plugin marketplace add rezzminator/professor":   "marketplace unreachable",
		first + " plugin install handoff-compaction@professor -y": "plugin not found",
	}}
	var out bytes.Buffer
	err := pluginEngine(home, binary, first, second, runner, &out, true).ensureClaudePlugins(context.Background())
	if err == nil || !strings.Contains(err.Error(), first) {
		t.Fatalf("err=%v, want a failure naming %s\n%s", err, first, out.String())
	}
	wantLine := "FAIL    claude plugin handoff-compaction@professor in " + first
	if !strings.Contains(out.String(), wantLine) || !strings.Contains(out.String(), "plugin not found") {
		t.Fatalf("output missing %q with stderr:\n%s", wantLine, out.String())
	}
	// A bare name that fails to install names the entry, the repository pfm
	// tried and the repair, in the install's own FAIL line.
	wantIn(t, out.String(),
		`claude.plugins entry "handoff-compaction"`,
		"github.com/rezzminator/professor",
		"fix or remove the entry in claude.plugins if that marketplace does not list it",
		BareClaudePluginRepair("handoff-compaction"),
	)
	if len(runner.calls) != 2*len(testPlugins) {
		t.Fatalf("other plugins did not continue: %v", runner.calls)
	}
	if runner.calls[len(runner.calls)-1].argv != "plugin install "+testPlugins[len(testPlugins)-1].ID+" -y" {
		t.Fatal(runner.calls)
	}
}

func TestEnsureClaudePluginsMarketplaceAlreadyAddedIsNotAFailure(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	runner := &pluginRunner{fail: map[string]string{
		first + " plugin marketplace add rezzminator/professor": "already installed",
	}}
	var out bytes.Buffer
	if err := pluginEngine(home, binary, first, second, runner, &out, true).ensureClaudePlugins(
		context.Background(),
	); err != nil {
		t.Fatalf("an already-added marketplace failed the step: %v\n%s", err, out.String())
	}
}

func TestEnsureClaudePluginsDryRunSaysWhatWouldRun(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	runner := &pluginRunner{}
	var out bytes.Buffer
	installer := pluginEngine(home, binary, first, second, runner, &out, false)
	must(t, installer.ensureClaudePlugins(
		context.Background(),
	))
	if len(runner.calls) != 0 {
		t.Fatalf("dry run executed %v", runner.calls)
	}
	var want string
	for _, plugin := range testPlugins {
		want += "  change  run CLAUDE_CONFIG_DIR=" + first + " " + binary + " plugin marketplace add " + plugin.Source +
			" && " + binary + " plugin install " + plugin.ID + " -y\n"
	}
	if out.String() != want {
		t.Fatalf("output =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestEnsureClaudePluginsUnresolvedBinaryIsAVisibleSkip(t *testing.T) {
	home, _, first, second := pluginFixture(t)
	t.Setenv("PATH", t.TempDir())
	runner := &pluginRunner{}
	var out bytes.Buffer
	must(t, pluginEngine(home, "no-such-claude", first, second, runner, &out, true).ensureClaudePlugins(
		context.Background(),
	))
	if len(runner.calls) != 0 {
		t.Fatalf("unresolved binary still ran %v", runner.calls)
	}
	var want string
	for _, plugin := range testPlugins {
		want += "  skip    claude plugin " + plugin.ID + " in " + first +
			": real claude binary not resolved: configured Claude binary not found: no-such-claude\n"
	}
	if out.String() != want {
		t.Fatalf("output =\n%s\nwant\n%s", out.String(), want)
	}
}

func TestInstallRunsTheClaudePluginStep(t *testing.T) {
	home, binary, _, _ := pluginFixture(t)
	store := filepath.Join(home, ".claude")
	runner := &pluginRunner{}
	var out bytes.Buffer
	if _, err := Run(context.Background(), Options{
		Mode:          ModeApply,
		Home:          home,
		ConfigDir:     store,
		ClaudeBinary:  binary,
		ProcessRunner: runner,
		Runner:        &outputRunner{printOutput: "state = not running\n"},
		ConfigPath:    testConfigPath(t),
		ClaudePlugins: pfmconfig.DefaultClaudePlugins(),
		Stdout:        &out,
	}); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	// A host with no roster has only the store as a config dir: the step runs
	// no claude command there.
	if len(runner.calls) != 0 {
		t.Fatalf("claude calls = %v, want none\n%s", runner.calls, out.String())
	}
	wantOutputLines(t, out.String(), []string{
		"  skip    claude plugins: not run — no account roster, so the only config dir is the Claude store " + store +
			", where a claude process writes account identity; add an account to pfm.config.json and rerun pfm install --yes",
	}, "claude plugin")
}

func TestClaudePluginDoorLeavesSettingsEnvAlone(t *testing.T) {
	for _, test := range []struct{ name, content string }{
		{"env absent", "{}\n"},
		{"operator env", "{\"env\":{\"CLAUDE_CODE_AUTO_COMPACT_WINDOW\":\"250000\"}}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			path := filepath.Join(first, "settings.json")
			writeFixture(t, path, test.content)
			var out bytes.Buffer
			installer := pluginEngine(home, binary, first, second, &pluginRunner{}, &out, true)
			mustEnsure(t, installer)
			got, err := os.ReadFile(path)
			if err != nil || string(got) != test.content {
				t.Fatalf("settings=%q err=%v, want %q", got, err, test.content)
			}
		})
	}
}

func TestClaudePluginFailedCommandKeepsItsWrites(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	writeFixture(t, filepath.Join(second, "settings.json"), "{}\n")
	argv := "plugin install " + testPlugins[0].ID + " -y"
	runner := &pluginRunner{fail: map[string]string{second + " " + argv: "plugin failed"}}
	settings := `{"enabledPlugins":{"bad":true}}`
	plugins := `{"plugins":{}}`
	runner.onRun = func(dir, command string) {
		if dir == second && command == argv {
			writeFixture(t, filepath.Join(dir, "settings.json"), settings)
			writeFixture(t, filepath.Join(dir, "plugins", "installed_plugins.json"), plugins)
		}
	}
	var output bytes.Buffer
	installer := pluginEngine(home, binary, first, second, runner, &output, true)
	installer.options.PrimaryConfigDir = second
	err := installer.ensureClaudePlugins(context.Background())
	want := "claude plugin " + testPlugins[0].ID + " in " + second + ": " + argv +
		`: exit 1 stderr="plugin failed" — ` + BareClaudePluginRepair(testPlugins[0].Name)
	if err == nil || err.Error() != want || !strings.Contains(output.String(), "  FAIL    "+want+"\n") {
		t.Fatalf("failure = %v, want %q\n%s", err, want, output.String())
	}
	for path, content := range map[string]string{
		filepath.Join(second, "settings.json"):                     settings,
		filepath.Join(second, "plugins", "installed_plugins.json"): plugins,
	} {
		wantContent(t, path, content)
	}
}

func TestClaudePluginStepFailsUnreadableState(t *testing.T) {
	for _, record := range []bool{false, true} {
		t.Run(fmt.Sprint(record), func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			path := filepath.Join(first, "settings.json")
			state := "settings"
			if record {
				path = filepath.Join(first, "plugins", "installed_plugins.json")
				state = "install record"
			}
			writeFixture(t, path, "{")
			runner := &pluginRunner{}
			var output bytes.Buffer
			installer := pluginEngine(home, binary, first, second, runner, &output, true)
			err := installer.ensureClaudePlugins(context.Background())
			want := "claude plugins in " + first + ": " + state + " unreadable, state unknown: parse " +
				path + ": unexpected end of JSON input"
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if output.String() != "  FAIL    "+want+"\n" || len(runner.calls) != 0 {
				t.Fatalf(
					"output = %q calls=%v, want the complete FAIL line and no commands",
					output.String(),
					runner.calls,
				)
			}
		})
	}
}

func TestClaudePluginGapsNamesEnabledRetiredPlugins(t *testing.T) {
	for _, row := range []struct {
		id        string
		enabled   bool
		warning   bool
		successor string
	}{
		{"old-effort@old-effort", true, true, "thinking-harder"},
		{"old-effort@old-effort", false, false, "thinking-harder"},
		{"old-effort@professor", true, true, "thinking-harder"},
		{"thinking-harder@old-market", true, true, "thinking-harder"},
		{"thinking-harder@professor", true, false, "thinking-harder"},
		{"old-compact@old-compact-dev", true, true, "handoff-compaction"},
		{"old-compact@old-compact-dev", false, false, "handoff-compaction"},
		{"handoff-compaction@professor", true, false, "handoff-compaction"},
	} {
		t.Run(fmt.Sprintf("%s enabled=%v", row.id, row.enabled), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			raw, err := json.Marshal(map[string]any{"enabledPlugins": map[string]bool{row.id: row.enabled}})
			must(t, err)
			must(t, os.WriteFile(path, raw, 0o600))
			gaps, err := ClaudePluginGaps(path, nil, testRetiredPlugins)
			must(t, err)
			var want []ClaudePluginGap
			if row.warning {
				want = []ClaudePluginGap{
					{
						Problem: "plugin " + row.id + " retired (now " + row.successor + ") but still enabled in " + path,
						Fix: "claude plugin uninstall " + row.id + " --scope user; if claude.plugins still lists it, replace that entry with " +
							row.successor,
					},
				}
			}
			if !reflect.DeepEqual(gaps, want) {
				t.Fatalf("retired plugin gaps = %+v, want %+v", gaps, want)
			}
		})
	}
}

// The plugin and env steps take their Options from the machine config.
func TestConfigureClaudePluginsReadsTheMachineConfig(t *testing.T) {
	machine := pfmconfig.Defaults(t.TempDir(), nil)
	machine.Claude.Plugins = []pfmconfig.ClaudePlugin{{ID: "callmeter"}}
	machine.Claude.Env = map[string]string{"X": "1"}
	machine.Sources[pfmconfig.KeyClaudePlugins] = pfmconfig.SourceFile
	options := Options{Home: "/h", Env: &paths.MapEnv{Values: map[string]string{paths.EnvCostLedgerDir: "/ledger"}}}
	ConfigureClaudePlugins(&options, machine)
	if !reflect.DeepEqual(options.ClaudePlugins, machine.Claude.Plugins) {
		t.Fatalf("plugins = %v, want %v", options.ClaudePlugins, machine.Claude.Plugins)
	}
	want := map[string]string{"X": "1", pfmconfig.CallmeterCostLedgerDirEnv: "/ledger"}
	if !reflect.DeepEqual(options.ClaudeEnv, want) {
		t.Fatalf("env = %v, want %v", options.ClaudeEnv, want)
	}
	defaults := Options{}
	ConfigureClaudePlugins(&defaults, pfmconfig.Defaults(t.TempDir(), nil))
	if !reflect.DeepEqual(defaults.ClaudePlugins, pfmconfig.DefaultClaudePlugins()) {
		t.Fatalf(
			"unset claude.plugins = %v, want the default list %v",
			defaults.ClaudePlugins,
			pfmconfig.DefaultClaudePlugins(),
		)
	}
}

// With the retired lists unread nobody knows which plugin a new one replaces:
// none is installed or enabled beside a predecessor still enabled.
func TestClaudePluginStepInstallsNoReplacementWhileTheListsAreUnread(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	settings := filepath.Join(first, "settings.json")
	const enabledOld = `{"enabledPlugins":{"former@professor":true}}`
	writeFixture(t, settings, enabledOld)
	repo := t.TempDir()
	writeFixture(t, filepath.Join(repo, filepath.FromSlash(retired.FileRel)), "{")
	runner := &pluginRunner{}
	var output bytes.Buffer
	installer := pluginEngine(home, binary, first, second, runner, &output, true)
	installer.options.retired, installer.options.SourceRepo = nil, repo
	err := installer.ensureClaudePlugins(context.Background())
	if err == nil || !strings.Contains(err.Error(), "the retired plugin lists are unread") {
		t.Fatalf("err = %v, want the unread lists named\n%s", err, output.String())
	}
	for _, call := range runner.calls {
		if strings.HasPrefix(call.argv, "plugin install ") {
			t.Fatalf("installed %q with the lists unread\n%s", call.argv, output.String())
		}
	}
	wantContent(t, settings, enabledOld)
}
