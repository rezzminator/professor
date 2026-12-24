package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestPluginRenamesAreRetired: every renamed plugin's old id is filed under
// its successor in the shipped retired lists, so install retires its copies
// and the config migration names the same successor.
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

// TestMigrateRenamedPluginsCarriesTheUserOver: an install over a renamed
// plugin's user, from the release or a checkout, rewrites pfm.config.json
// (backup kept), installs and enables the successor, moves the old id's
// pluginConfigs entry to it (settings backup kept; the successor's own entry
// wins) and merges the state and log folders; a second install changes nothing.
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
			if err != nil {
				t.Fatal(err)
			}
			original := `{"version":2,"claude":{"plugins":["` + tc.from + `"],"env":` + string(encodedEnv) + `}}`
			writeFixture(t, config, original)
			inst.options.MCPConfigPath = config
			inst.options.ClaudePlugins = bareList(tc.from)
			inst.options.ClaudeEnv = maps.Clone(env)
			logs := filepath.Join(home, "plugin-logs")
			configs := `"` + tc.from + `@professor":` + options + `,"mine@other":{"options":{"a":1}}`
			want := options
			if tc.ownConfig != "" {
				configs += `,"` + tc.to + `@professor":` + tc.ownConfig
				want = tc.ownConfig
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
				if err := inst.ensureClaudePlugins(context.Background()); err != nil {
					t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
				}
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
				if got := readFixture(t, config); got != original {
					t.Fatalf("%s = %s, want it as it was: %s", config, got, original)
				}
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
				if got := readFixture(t, settingsPath); got != before {
					t.Fatalf("%s = %s, want it as it was: %s", settingsPath, got, before)
				}
				for _, path := range []string{
					filepath.Join(stateOld, "app", "s1", "state.json"), filepath.Join(logs, tc.from, "info.jsonl"),
				} {
					if _, err := os.Lstat(path); err != nil {
						t.Fatalf("%s gone while %s is blocked: %v\n%s", path, tc.to, err, out.String())
					}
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
			if err := json.Unmarshal([]byte(readFixture(t, config)), &file); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(file.Claude.Plugins, []string{tc.to}) || !maps.Equal(file.Claude.Env, wantEnv) {
				t.Fatalf("%s claude = %+v, want plugins [%s], env %v", config, file.Claude, tc.to, wantEnv)
			}
			backup := filepath.Join(home, ".local", "state", "pfm", "config-backups",
				"pfm.config.json.pre-professor-20261215-120000")
			if got := readFixture(t, backup); got != original {
				t.Fatalf("backup %s = %q, want %q", backup, got, original)
			}
			if !maps.Equal(inst.options.ClaudeEnv, wantEnv) {
				t.Fatalf("planned claude.env = %v, want %v", inst.options.ClaudeEnv, wantEnv)
			}
			var settings struct {
				Enabled map[string]bool            `json:"enabledPlugins"`
				Configs map[string]json.RawMessage `json:"pluginConfigs"`
			}
			if err := json.Unmarshal([]byte(readFixture(t, settingsPath)), &settings); err != nil {
				t.Fatal(err)
			}
			if want := map[string]bool{tc.to + "@professor": true}; !maps.Equal(settings.Enabled, want) {
				t.Fatalf("enabledPlugins = %v, want %v\n%s", settings.Enabled, want, out.String())
			}
			gotConfigs := map[string]string{}
			for id, raw := range settings.Configs {
				var compact bytes.Buffer
				if err := json.Compact(&compact, raw); err != nil {
					t.Fatal(err)
				}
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
			if _, err := os.Lstat(signal); err != nil {
				t.Fatalf("open chats were not told to reload: %v\n%s", err, out.String())
			}
			if tc.mergesOldFolder {
				stateNew := filepath.Join(home, ".local", "state", tc.to)
				if got := treeOf(t, stateNew); !maps.Equal(got, map[string]string{"app/s1/state.json": "{}"}) {
					t.Fatalf("%s = %v, want the old session's state.json", stateNew, got)
				}
				if got := readFixture(t, filepath.Join(logs, tc.to, "info.jsonl")); got != "old\nnew\n" {
					t.Fatalf("merged log = %q, want old then new\n%s", got, out.String())
				}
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

	err := inst.mergeRenamedDir(old, target, pluginRename{"forward-compaction", "handoff-compaction"})
	if err == nil {
		t.Fatalf("mergeRenamedDir into a file = nil, want an error\n%s", out.String())
	}
	if inst.report.Failed != 1 || !strings.Contains(out.String(), "  FAIL    plugin rename forward-compaction → "+
		"handoff-compaction: merge "+old+" into "+target+": ") {
		t.Fatalf("report.Failed = %d, output %q: want one FAIL row naming the merge", inst.report.Failed, out.String())
	}
	if got := readFixture(t, filepath.Join(old, "install-id")); got != "old-id" {
		t.Fatalf("%s/install-id = %q, want old-id kept", old, got)
	}
}
