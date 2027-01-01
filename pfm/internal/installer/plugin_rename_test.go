package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// Install and the config migration both read the successor from the retired lists.
func TestPluginRenamesAreRetired(t *testing.T) {
	shipped := shippedRetiredPlugins(t)
	if len(pluginRenames) == 0 {
		t.Fatal("pluginRenames is empty")
	}
	for _, rename := range pluginRenames {
		if !slices.Contains(shipped.ClaudePlugins[rename.to], rename.from+"@professor") {
			t.Errorf("retired lists file %v under %s, want %s@professor among them",
				shipped.ClaudePlugins[rename.to], rename.to, rename.from)
		}
	}
	if got, want := shipped.ClaudePlugins["thinking-harder"],
		[]string{"auto-effort@professor", "auto-effort-control@professor"}; !slices.Equal(got, want) {
		t.Errorf("retired lists file %v under thinking-harder, want %v", got, want)
	}
	renames := PluginRenameConfig(shipped.ClaudePlugins)
	for _, former := range []string{"auto-effort", "auto-effort-control"} {
		if got := renames.Names[former]; got != "thinking-harder" {
			t.Errorf("Names[%s] = %q, want thinking-harder", former, got)
		}
	}
	if got := renames.EnvPrefixes["AUTO_EFFORT_"]; got != "THINKING_HARDER_" {
		t.Errorf("EnvPrefixes[AUTO_EFFORT_] = %q, want THINKING_HARDER_", got)
	}
	if got := renames.Names["forward-compaction"]; got != "handoff-compaction" {
		t.Errorf("Names[forward-compaction] = %q, want handoff-compaction", got)
	}
	if got := renames.EnvPrefixes["FORWARD_COMPACTION_"]; got != "HANDOFF_COMPACTION_" {
		t.Errorf("EnvPrefixes[FORWARD_COMPACTION_] = %q, want HANDOFF_COMPACTION_", got)
	}
}

// A renamed plugin's user keeps config, options, state and logs; a second install changes nothing.
func TestMigrateRenamedPluginsCarriesTheUserOver(t *testing.T) {
	const options = `{"options":{"floor":"high","models":["subagent:*"]}}`
	const newer = `{"options":{"floor":"low"}}`
	for _, tc := range []struct {
		name, from, to  string
		checkout        bool
		ownConfig       string // the successor's pluginConfigs entry before the install
		envFrom, envTo  string // "" when the former name carries no variables of its own
		mergesOldFolder bool   // false for a former name whose folders the successor never takes over
		blocked         bool   // a first install cannot install the successor: its submodule is not checked out
		unread          bool   // a first install cannot read the retired lists
	}{
		{
			name: "release", from: "forward-compaction", to: "handoff-compaction",
			envFrom: "FORWARD_COMPACTION_DEBUG", envTo: "HANDOFF_COMPACTION_DEBUG", mergesOldFolder: true,
		},
		{
			name: "checkout", from: "forward-compaction", to: "handoff-compaction", checkout: true,
			envFrom: "FORWARD_COMPACTION_DEBUG", envTo: "HANDOFF_COMPACTION_DEBUG", mergesOldFolder: true,
		},
		{
			name: "successor blocked, then installable", from: "auto-effort", to: "thinking-harder",
			envFrom: "AUTO_EFFORT_FLOOR", envTo: "THINKING_HARDER_FLOOR", mergesOldFolder: true,
			checkout: true, blocked: true,
		},
		{
			name: "thinking harder", from: "auto-effort", to: "thinking-harder",
			envFrom: "AUTO_EFFORT_FLOOR", envTo: "THINKING_HARDER_FLOOR", mergesOldFolder: true,
			unread: true,
		},
		{
			name: "both ids configured", from: "auto-effort", to: "thinking-harder", ownConfig: newer,
			envFrom: "AUTO_EFFORT_FLOOR", envTo: "THINKING_HARDER_FLOOR", mergesOldFolder: true,
		},
		{name: "two renames behind", from: "auto-effort-control", to: "thinking-harder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			runner := &pluginRunner{}
			simulateClaude(t, runner)
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.stamp = "20261215-120000"
			inst.options.retired = shippedRetiredPlugins(t)
			inst.options.Env = &paths.MapEnv{}
			if tc.checkout {
				inst.options.ClaudePluginsFromCheckout = true
				inst.options.SourceRepo = writeMarketplaceClone(t, []string{tc.to}, []string{tc.to})
			}
			env := map[string]string{"AUTO_EFFORT_CONTROL_FLOOR": "low"} // no successor ever read it
			wantEnv := maps.Clone(env)
			if tc.envFrom != "" {
				env[tc.envFrom], wantEnv[tc.envTo] = "1", "1"
			}
			config := filepath.Join(home, "clone", "pfm.config.json")
			encodedEnv, err := json.Marshal(env)
			must(t, err)
			original := `{"version":2,"claude":{"plugins":["` + tc.from + `"],"env":` + string(encodedEnv) + `}}`
			writeFixture(t, config, original)
			inst.options.ConfigPath = config
			inst.options.ClaudePlugins = bareList(tc.from)
			inst.options.ClaudeEnv = maps.Clone(env)
			logs := filepath.Join(home, "plugin-logs")
			configs := `"` + tc.from + `@professor":` + options + `,"mine@other":{"options":{"a":1}}`
			want := options
			if tc.ownConfig != "" {
				configs += `,"` + tc.to + `@professor":` + tc.ownConfig
				want = `{"options":{"floor":"low","models":["subagent:*"]}}`
			}
			settingsPath := filepath.Join(first, "settings.json")
			writeFixture(t, settingsPath, `{"enabledPlugins":{"`+tc.from+`@professor":true},"env":{"PLUGIN_LOG_DIR":"`+
				logs+`"},"pluginConfigs":{`+configs+`}}`)
			writeFixture(t, filepath.Join(logs, tc.from, "info.jsonl"), "old\n")
			writeFixture(t, filepath.Join(logs, tc.to, "info.jsonl"), "new\n")
			writeInstalledPlugins(t, first, tc.from+"@professor")
			stateOld := filepath.Join(home, ".local", "state", tc.from)
			if tc.mergesOldFolder {
				writeFixture(t, filepath.Join(stateOld, "app", "s1", "state.json"), "{}")
			}
			install := func() {
				t.Helper()
				if err := inst.migrateRenamedPlugins(); err != nil {
					t.Fatalf("migrateRenamedPlugins: %v\n%s", err, out.String())
				}
				mustEnsure(t, inst)
				if err := inst.mergeRenamedStates(); err != nil {
					t.Fatalf("mergeRenamedStates: %v\n%s", err, out.String())
				}
				if err := inst.retireClaudePlugins(); err != nil {
					t.Fatalf("retireClaudePlugins: %v\n%s", err, out.String())
				}
			}
			if tc.unread {
				lists, source := inst.options.retired, inst.options.SourceRepo
				inst.options.retired, inst.options.SourceRepo = nil, writeMarketplaceClone(t, nil, nil)
				inst.options.ClaudeSettings = map[string]any{"env": map[string]any{tc.envFrom: "1"}}
				if err := inst.migrateRenamedPlugins(); err != nil {
					t.Fatalf("install with the retired lists unread: %v\n%s", err, out.String())
				}
				if inst.retiredErr == nil {
					t.Fatal("the retired lists were read, want them unreadable")
				}
				// The plugin stays under its old name, so its variables do too, in the file and in this install.
				wantContent(t, config, original)
				if got := inst.options.ClaudePlugins; !slices.Equal(got, bareList(tc.from)) {
					t.Fatalf("planned plugins = %v, want %v", got, bareList(tc.from))
				}
				if got := inst.options.ClaudeEnv; !maps.Equal(got, env) {
					t.Fatalf("planned env = %v, want %v", got, env)
				}
				settingsEnv, _ := inst.options.ClaudeSettings["env"].(map[string]any)
				if !maps.Equal(settingsEnv, map[string]any{tc.envFrom: "1"}) {
					t.Fatalf("planned settings env = %v, want %s kept", settingsEnv, tc.envFrom)
				}
				inst.options.ClaudeSettings = nil
				inst.options.retired, inst.options.SourceRepo = lists, source
				inst.retiredRead, inst.retiredErr = false, nil
			}
			if tc.blocked {
				ready := inst.options.SourceRepo
				inst.options.SourceRepo = writeMarketplaceClone(t, []string{tc.to}, nil)
				before := readFixture(t, settingsPath)
				if err := inst.migrateRenamedPlugins(); err != nil {
					t.Fatalf("blocked install: %v\n%s", err, out.String())
				}
				failure := "plugin " + tc.to + " is not installed with claude.pluginSource checkout"
				err := inst.ensureClaudePlugins(context.Background())
				if err == nil || !strings.Contains(err.Error(), failure) {
					t.Fatalf("ensureClaudePlugins = %v, want %q\n%s", err, failure, out.String())
				}
				for _, step := range []func() error{inst.mergeRenamedStates, inst.retireClaudePlugins} {
					if err := step(); err != nil {
						t.Fatalf("blocked install: %v\n%s", err, out.String())
					}
				}
				// The plugin still installed keeps the only variable names it reads.
				if got := readFixture(t, config); !strings.Contains(got, `"`+tc.envFrom+`"`) {
					t.Fatalf("%s = %s, want %s kept while %s is blocked", config, got, tc.envFrom, tc.to)
				}
				wantContent(t, settingsPath, before)
				for _, path := range []string{
					filepath.Join(stateOld, "app", "s1", "state.json"), filepath.Join(logs, tc.from, "info.jsonl"),
				} {
					wantPresent(t, path)
				}
				inst.options.SourceRepo = ready
			}
			install()

			var file struct {
				Claude struct {
					Plugins []string          `json:"plugins"`
					Env     map[string]string `json:"env"`
				} `json:"claude"`
			}
			must(t, json.Unmarshal([]byte(readFixture(t, config)), &file))
			if !slices.Equal(file.Claude.Plugins, []string{tc.to}) || !maps.Equal(file.Claude.Env, wantEnv) {
				t.Fatalf("%s claude = %+v, want plugins [%s], env %v", config, file.Claude, tc.to, wantEnv)
			}
			backup := filepath.Join(home, ".local", "state", "pfm", "config-backups",
				"pfm.config.json.pre-professor-20261215-120000")
			wantContent(t, backup, original)
			if !maps.Equal(inst.options.ClaudeEnv, wantEnv) {
				t.Fatalf("planned claude.env = %v, want %v", inst.options.ClaudeEnv, wantEnv)
			}
			var settings struct {
				Enabled map[string]bool            `json:"enabledPlugins"`
				Configs map[string]json.RawMessage `json:"pluginConfigs"`
			}
			must(t, json.Unmarshal([]byte(readFixture(t, settingsPath)), &settings))
			if want := map[string]bool{tc.to + "@professor": true}; !maps.Equal(settings.Enabled, want) {
				t.Fatalf("enabledPlugins = %v, want %v\n%s", settings.Enabled, want, out.String())
			}
			gotConfigs := map[string]string{}
			for id, raw := range settings.Configs {
				var compact bytes.Buffer
				must(t, json.Compact(&compact, raw))
				gotConfigs[id] = compact.String()
			}
			wantConfigs := map[string]string{tc.to + "@professor": want, "mine@other": `{"options":{"a":1}}`}
			if !maps.Equal(gotConfigs, wantConfigs) {
				t.Fatalf("pluginConfigs = %v, want %v\n%s", gotConfigs, wantConfigs, out.String())
			}
			kept := readFixture(t, filepath.Join(filepath.Dir(backup), "settings.json.pre-professor-20261215-120000"))
			if !strings.Contains(kept, tc.from+"@professor") {
				t.Fatalf("settings backup = %q, want the pluginConfigs of %s@professor", kept, tc.from)
			}
			installed := false
			for _, call := range runner.calls {
				installed = installed || strings.HasPrefix(call.argv, "plugin install "+tc.to+"@professor")
			}
			if !installed {
				t.Fatalf("no plugin install %s@professor among %v\n%s", tc.to, runner.calls, out.String())
			}
			signal := paths.ProfessorReloadSignal(home)
			wantPresent(t, signal)
			if tc.mergesOldFolder {
				stateNew := filepath.Join(home, ".local", "state", tc.to)
				if got := treeOf(t, stateNew); !maps.Equal(got, map[string]string{"app/s1/state.json": "{}"}) {
					t.Fatalf("%s = %v, want the old session's state.json", stateNew, got)
				}
				wantContent(t, filepath.Join(logs, tc.to, "info.jsonl"), "old\nnew\n")
			}
			for _, gone := range []string{stateOld, filepath.Join(logs, tc.from)} {
				if _, err := os.Lstat(gone); !os.IsNotExist(err) {
					t.Fatalf("%s still there: %v\n%s", gone, err, out.String())
				}
			}
			before, tree := out.Len(), treeOf(t, home)
			install()
			if got := treeOf(t, home); !maps.Equal(got, tree) {
				t.Fatalf("a second install rewrote files under %s\n%s", home, out.String()[before:])
			}
			if again := out.String()[before:]; strings.Contains(again, tc.from) {
				t.Fatalf("a second install named %s again: %q", tc.from, again)
			}
		})
	}
}

func TestMigrateCachePluginIntoProfessor(t *testing.T) {
	const current, older, professor = "cache-live-control@professor", "cache-keepwarm@professor", "professor@professor"
	const oldOptions = `{"mainTtl":"1h","raiseAfterExpiries":1,"resumeGuard":"warn","ttlNotice":true}`
	const mergedOptions = `{"mainTtl":"5m","raiseAfterExpiries":1,"resumeGuard":"warn","ttlNotice":true,"summaries":"block"}`
	for _, tc := range []struct {
		name, plugins, oldID, env, wantEnv, wantPlugin, options, professorOptions, wantOptions string
		oldState, newState, xdg, onlySaved                                                     bool
	}{
		{
			name: "options only", plugins: `"professor"`, oldID: current, onlySaved: true,
			options: oldOptions, wantPlugin: "professor", wantOptions: oldOptions,
		},
		{
			name: "both plugins listed and configured", plugins: `"cache-live-control","professor"`, oldID: current,
			options: oldOptions, professorOptions: `{"mainTtl":"5m","summaries":"block"}`, wantOptions: mergedOptions,
			wantPlugin: "professor",
		},
		{name: "old plugin listed alone", plugins: `"cache-live-control"`, oldID: current, wantPlugin: "professor"},
		{
			name: "full id listed alone", plugins: `"cache-live-control@professor"`, oldID: current,
			options: oldOptions, wantPlugin: professor, wantOptions: oldOptions,
		},
		{
			name: "environment settings", plugins: `"professor"`, oldID: current, wantPlugin: "professor",
			env: `{"CACHE_LIVE_CONTROL_RESUME_GUARD":"warn","CACHE_LIVE_CONTROL_SUBAGENT_TTL":"1h",` +
				`"CACHE_LIVE_CONTROL_AGENTS_TTL":"5m","CACHE_LIVE_CONTROL_KEEPWARM_STATE_DIR":"custom","KEEP_ME":"1"}`,
			wantEnv: `{"PROFESSOR_RESUME_GUARD":"warn","PROFESSOR_SUBAGENT_TTL":"1h",` +
				`"PROFESSOR_KEEPWARM_STATE_DIR":"custom","KEEP_ME":"1"}`,
		},
		{name: "state folder", plugins: `"professor"`, oldID: current, wantPlugin: "professor", oldState: true},
		{
			name: "both state folders", plugins: `"professor"`, oldID: current, wantPlugin: "professor",
			oldState: true, newState: true,
		},
		{
			name: "older name", plugins: `"cache-keepwarm"`, oldID: older, wantPlugin: "professor",
			options: oldOptions, wantOptions: oldOptions,
			env:     `{"CACHE_KEEPWARM_RESUME_GUARD":"warn","CACHE_KEEPWARM_AGENTS_TTL":"1h"}`,
			wantEnv: `{"PROFESSOR_RESUME_GUARD":"warn","PROFESSOR_SUBAGENT_TTL":"1h"}`, oldState: true, xdg: true,
		},
		{name: "never installed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			runner := &pluginRunner{}
			simulateClaude(t, runner)
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.stamp = "20261215-120000"
			inst.options.retired = shippedRetiredPlugins(t)
			env := &paths.MapEnv{}
			stateRoot := filepath.Join(home, ".local", "state")
			if tc.xdg {
				stateRoot = filepath.Join(home, "state")
				env.Values = map[string]string{"XDG_STATE_HOME": stateRoot}
			}
			inst.options.Env = env
			oldName, _, _ := strings.Cut(tc.oldID, "@")
			oldState := filepath.Join(stateRoot, oldName, "keepwarm", "sessions")
			newState := filepath.Join(stateRoot, "professor", "keepwarm", "sessions")
			if tc.oldState {
				writeFixture(t, filepath.Join(oldState, "old-session.json"), `{"v":1}`)
			}
			if tc.newState {
				writeFixture(t, filepath.Join(newState, "new-session.json"), `{"v":1,"active":true}`)
				writeFixture(t, filepath.Join(oldState, "same-session.json"), `{"v":1,"active":false}`)
				writeFixture(t, filepath.Join(newState, "same-session.json"), `{"v":1,"active":true}`)
			}

			configPath := filepath.Join(home, pfmconfig.FileName)
			claude := map[string]json.RawMessage{}
			if tc.plugins != "" {
				claude["plugins"] = json.RawMessage(`[` + tc.plugins + `]`)
			}
			if tc.env != "" {
				claude["env"] = json.RawMessage(tc.env)
			}
			rawConfig, err := json.Marshal(map[string]any{"version": 2, "claude": claude})
			must(t, err)
			writeFixture(t, configPath, string(rawConfig))
			settingsPath := filepath.Join(first, claudeSettingsName)
			enabled := map[string]bool{}
			configs := map[string]json.RawMessage{}
			var installed []string
			if tc.oldID != "" && !tc.onlySaved {
				enabled[tc.oldID] = true
				installed = append(installed, tc.oldID)
			}
			if tc.wantPlugin == professor || tc.professorOptions != "" {
				enabled[professor] = true
				installed = append(installed, professor)
			}
			if tc.options != "" {
				configs[tc.oldID] = json.RawMessage(`{"options":` + tc.options + `}`)
			}
			if tc.professorOptions != "" {
				configs[professor] = json.RawMessage(`{"options":` + tc.professorOptions + `}`)
			}
			raw, err := json.Marshal(map[string]any{"enabledPlugins": enabled, "pluginConfigs": configs})
			must(t, err)
			writeFixture(t, settingsPath, string(raw))
			writeInstalledPlugins(t, first, installed...)

			install := func() {
				t.Helper()
				machine, err := pfmconfig.Load(configPath, home, nil)
				must(t, err)
				ConfigureClaudePlugins(&inst.options, machine)
				inst.options.ConfigPath = configPath
				must(t, inst.migrateRenamedPlugins())
				mustEnsure(t, inst)
				must(t, inst.mergeRenamedStates())
				must(t, inst.retireClaudePlugins())
			}
			install()

			machine, err := pfmconfig.Load(configPath, home, nil)
			must(t, err)
			wantNames := []string{tc.wantPlugin}
			if tc.wantPlugin == "" {
				wantNames = []string{
					"handoff-compaction",
					"thinking-harder",
					"god-speed",
					"engine-sync",
					"flights",
					"crosschat",
					"professor",
				}
			}
			wantPlugins := bareList(wantNames...)
			if !slices.Equal(machine.Claude.Plugins, wantPlugins) ||
				!slices.Equal(inst.options.ClaudePlugins, wantPlugins) {
				t.Fatalf(
					"plugins in file = %v, planned = %v; want %v",
					machine.Claude.Plugins,
					inst.options.ClaudePlugins,
					wantPlugins,
				)
			}
			wantEnv := map[string]string{}
			if tc.wantEnv != "" {
				must(t, json.Unmarshal([]byte(tc.wantEnv), &wantEnv))
			}
			if !maps.Equal(machine.Claude.Env, wantEnv) || !maps.Equal(inst.options.ClaudeEnv, wantEnv) {
				t.Fatalf("env in file = %v, planned = %v; want %v", machine.Claude.Env, inst.options.ClaudeEnv, wantEnv)
			}
			wantEnabled := map[string]any{}
			for _, name := range wantNames {
				if !strings.Contains(name, "@") {
					name += "@professor"
				}
				wantEnabled[name] = true
			}
			wantConfigs := map[string]any{}
			if tc.wantOptions != "" {
				wantConfigs[professor] = map[string]any{"options": decodedSettings(t, tc.wantOptions)}
			}
			wantSettings := map[string]any{"enabledPlugins": wantEnabled, "pluginConfigs": wantConfigs}
			if got := decodedSettings(t, readFixture(t, settingsPath)); !reflect.DeepEqual(got, wantSettings) {
				t.Fatalf("settings = %v, want %v\n%s", got, wantSettings, out.String())
			}
			if tc.oldState {
				wantContent(t, filepath.Join(newState, "old-session.json"), `{"v":1}`)
				if _, err := os.Lstat(filepath.Join(stateRoot, oldName)); !os.IsNotExist(err) {
					t.Fatalf("retired plugin state directory remains: %v", err)
				}
			} else if !tc.newState {
				_, err := os.Lstat(newState)
				if !os.IsNotExist(err) {
					t.Fatalf("state directory %s created: %v", newState, err)
				}
			}
			if tc.newState {
				wantContent(t, filepath.Join(newState, "new-session.json"), `{"v":1,"active":true}`)
				wantContent(t, filepath.Join(newState, "same-session.json"), `{"v":1,"active":true}`)
				backup := filepath.Join(
					stateRoot,
					"professor.pre-professor-20261215-120000",
					"keepwarm",
					"sessions",
					"same-session.json",
				)
				wantContent(t, backup, `{"v":1,"active":false}`)
			}
			before := treeOf(t, home)
			install()
			if !maps.Equal(treeOf(t, home), before) {
				t.Fatalf("second install changed the host\n%s", out.String())
			}
		})
	}
}

// TestMergeRenamedDirFailsLoudly: a merge that fails prints its FAIL row and
// counts as a failure, never only a change row and a non-zero exit.
func TestMergeRenamedDirFailsLoudly(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, &pluginRunner{}, &out, true)
	old := filepath.Join(home, ".local", "state", "forward-compaction")
	target := filepath.Join(home, ".local", "state", "handoff-compaction")
	writeFixture(t, filepath.Join(old, "install-id"), "old-id")
	writeFixture(t, target, "a file where the successor's folder belongs")

	err := inst.mergeRenamedDir(old, target, pluginRename{from: "forward-compaction", to: "handoff-compaction"})
	if err == nil {
		t.Fatalf("mergeRenamedDir into a file = nil, want an error\n%s", out.String())
	}
	if inst.report.Failed != 1 || !strings.Contains(out.String(), "  FAIL    plugin rename forward-compaction → "+
		"handoff-compaction: merge "+old+" into "+target+": ") {
		t.Fatalf("report.Failed = %d, output %q: want one FAIL row naming the merge", inst.report.Failed, out.String())
	}
	wantContent(t, filepath.Join(old, "install-id"), "old-id")
}
