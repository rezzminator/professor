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
	renames := PluginRenameConfig(shipped.ClaudePlugins)
	if got := renames.Names["forward-compaction"]; got != "handoff-compaction" {
		t.Errorf("Names[forward-compaction] = %q, want handoff-compaction", got)
	}
	if got := renames.EnvPrefixes["FORWARD_COMPACTION_"]; got != "HANDOFF_COMPACTION_" {
		t.Errorf("EnvPrefixes[FORWARD_COMPACTION_] = %q, want HANDOFF_COMPACTION_", got)
	}
}

// treeOf is every file under root as {relative path: content}.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		tree[rel] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// TestMergePluginDir: an absent target takes the old folder whole; a present
// one gains each entry it lacks, keeps its own on a clash, holds a *.jsonl
// both hold as old's lines then its own, merges a folder both hold the same
// way; the old folder goes either way.
func TestMergePluginDir(t *testing.T) {
	for _, tc := range []struct {
		name          string
		old, target   map[string]string
		want          map[string]string
		targetMissing bool
	}{
		{
			name: "target absent: renamed whole", targetMissing: true,
			old:  map[string]string{"app/s1/state.json": "old", "logs/info.jsonl": "a\n"},
			want: map[string]string{"app/s1/state.json": "old", "logs/info.jsonl": "a\n"},
		},
		{
			name:   "both present: a jsonl's repeated lines are kept once",
			old:    map[string]string{"facts/1.jsonl": "a\nb\nc\n", "facts/2.jsonl": "a\nb", "facts/3.jsonl": "a\n\na\n"},
			target: map[string]string{"facts/1.jsonl": "a\nb\nc\nd\n", "facts/2.jsonl": "b\nc\nb\n", "facts/3.jsonl": "a\n"},
			want:   map[string]string{"facts/1.jsonl": "a\nb\nc\nd\n", "facts/2.jsonl": "a\nb\nc\n", "facts/3.jsonl": "a\n\n"},
		},
		{
			name:   "both present: merged, the target newer",
			old:    map[string]string{"app/s1/state.json": "old", "app/s2/state.json": "s2", "install-id": "old-id", "logs/info.jsonl": "a\n", "logs/cut.jsonl": "x"},
			target: map[string]string{"app/s1/state.json": "new", "install-id": "new-id", "logs/info.jsonl": "b\n", "logs/cut.jsonl": "y\n"},
			want: map[string]string{
				"app/s1/state.json": "new", "app/s2/state.json": "s2", "install-id": "new-id",
				"logs/info.jsonl": "a\nb\n", "logs/cut.jsonl": "x\ny\n",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			old, target := filepath.Join(root, "old"), filepath.Join(root, "state", "new")
			for rel, content := range tc.old {
				writeFixture(t, filepath.Join(old, rel), content)
			}
			for rel, content := range tc.target {
				writeFixture(t, filepath.Join(target, rel), content)
			}
			if err := mergePluginDir(old, target); err != nil {
				t.Fatal(err)
			}
			if got := treeOf(t, target); !maps.Equal(got, tc.want) {
				t.Fatalf("%s = %v, want %v", target, got, tc.want)
			}
			if _, err := os.Lstat(old); !os.IsNotExist(err) {
				t.Fatalf("%s still there after the merge: %v", old, err)
			}
		})
	}
}

// TestMigrateRenamedPluginsCarriesTheUserOver: an install over a
// forward-compaction user, from the release or a checkout, rewrites
// pfm.config.json (backup kept), installs and enables handoff-compaction in
// its place, drops forward-compaction@professor and merges its state and log
// folders; a second pass finds nothing left to do.
func TestMigrateRenamedPluginsCarriesTheUserOver(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		name := "release"
		if checkout {
			name = "checkout"
		}
		t.Run(name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			runner := &pluginRunner{}
			simulateClaude(t, runner)
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.stamp = "20261215-120000"
			inst.options.retired = shippedRetiredPlugins(t)
			if checkout {
				inst.options.ClaudePluginsFromCheckout = true
				inst.options.SourceRepo = writeMarketplaceClone(
					t,
					[]string{"handoff-compaction"},
					[]string{"handoff-compaction"},
				)
			}
			config := filepath.Join(home, "clone", "pfm.config.json")
			original := `{"version":2,"claude":{"plugins":["forward-compaction"],` +
				`"env":{"FORWARD_COMPACTION_DEBUG":"1"}}}`
			writeFixture(t, config, original)
			inst.options.MCPConfigPath = config
			inst.options.ClaudePlugins = bareList("forward-compaction")
			inst.options.ClaudeEnv = map[string]string{"FORWARD_COMPACTION_DEBUG": "1"}
			logs := filepath.Join(home, "plugin-logs")
			writeFixture(t, filepath.Join(first, "settings.json"),
				`{"enabledPlugins":{"forward-compaction@professor":true},"env":{"PLUGIN_LOG_DIR":"`+logs+`"}}`)
			writeFixture(t, filepath.Join(logs, "forward-compaction", "info.jsonl"), "old\n")
			writeFixture(t, filepath.Join(logs, "forward-compaction", "notes.txt"), "kept")
			writeFixture(t, filepath.Join(logs, "handoff-compaction", "info.jsonl"), "new\n")
			writeInstalledPlugins(t, first, "forward-compaction@professor")
			writeFixture(
				t,
				filepath.Join(home, ".local", "state", "forward-compaction", "app", "s1", "state.json"),
				"{}",
			)

			if err := inst.migrateRenamedPlugins(); err != nil {
				t.Fatalf("migrateRenamedPlugins: %v\n%s", err, out.String())
			}
			if err := inst.retireClaudePlugins(); err != nil {
				t.Fatalf("retireClaudePlugins: %v\n%s", err, out.String())
			}
			if err := inst.ensureClaudePlugins(context.Background()); err != nil {
				t.Fatalf("ensureClaudePlugins: %v\n%s", err, out.String())
			}
			var file struct {
				Claude struct {
					Plugins []string          `json:"plugins"`
					Env     map[string]string `json:"env"`
				} `json:"claude"`
			}
			if err := json.Unmarshal([]byte(readFixture(t, config)), &file); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(file.Claude.Plugins, []string{"handoff-compaction"}) ||
				!maps.Equal(file.Claude.Env, map[string]string{"HANDOFF_COMPACTION_DEBUG": "1"}) {
				t.Fatalf(
					"%s claude = %+v, want plugins [handoff-compaction], env HANDOFF_COMPACTION_DEBUG=1",
					config,
					file.Claude,
				)
			}
			backup := filepath.Join(
				home,
				".local",
				"state",
				"pfm",
				"config-backups",
				"pfm.config.json.pre-professor-20261215-120000",
			)
			if got := readFixture(t, backup); got != original {
				t.Fatalf("backup %s = %q, want %q", backup, got, original)
			}
			if !maps.Equal(inst.options.ClaudeEnv, map[string]string{"HANDOFF_COMPACTION_DEBUG": "1"}) {
				t.Fatalf("planned claude.env = %v, want HANDOFF_COMPACTION_DEBUG=1", inst.options.ClaudeEnv)
			}
			var settings struct {
				Enabled map[string]bool `json:"enabledPlugins"`
			}
			if err := json.Unmarshal(
				[]byte(readFixture(t, filepath.Join(first, "settings.json"))),
				&settings,
			); err != nil {
				t.Fatal(err)
			}
			if want := map[string]bool{"handoff-compaction@professor": true}; !maps.Equal(settings.Enabled, want) {
				t.Fatalf("enabledPlugins = %v, want %v\n%s", settings.Enabled, want, out.String())
			}
			installed := false
			for _, call := range runner.calls {
				installed = installed || strings.HasPrefix(call.argv, "plugin install handoff-compaction@professor")
			}
			if !installed {
				t.Fatalf("no plugin install handoff-compaction@professor among %v\n%s", runner.calls, out.String())
			}
			stateNew := filepath.Join(home, ".local", "state", "handoff-compaction")
			if got := treeOf(t, stateNew); !maps.Equal(got, map[string]string{"app/s1/state.json": "{}"}) {
				t.Fatalf("%s = %v, want the old session's state.json", stateNew, got)
			}
			wantLogs := map[string]string{"info.jsonl": "old\nnew\n", "notes.txt": "kept"}
			if got := treeOf(t, filepath.Join(logs, "handoff-compaction")); !maps.Equal(got, wantLogs) {
				t.Fatalf("merged log folder = %v, want %v\n%s", got, wantLogs, out.String())
			}
			if _, err := os.Lstat(filepath.Join(logs, "forward-compaction")); !os.IsNotExist(err) {
				t.Fatalf("old log folder still there: %v\n%s", err, out.String())
			}
			before := out.Len()
			if err := inst.migrateRenamedPlugins(); err != nil {
				t.Fatal(err)
			}
			if again := out.String()[before:]; again != "" {
				t.Fatalf("a second pass printed %q, want nothing", again)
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
