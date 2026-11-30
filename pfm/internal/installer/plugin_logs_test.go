package installer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
)

func TestCheckoutInstallOwnsSharedPluginLogEnv(t *testing.T) {
	for _, tc := range []struct {
		name            string
		value           any
		explicit        bool
		previouslyOwned bool
	}{
		{name: "default-equal operator value", value: "{default}"},
		{name: "custom operator value", value: "/operator-logs"},
		{name: "changed owned value becomes operator-owned", value: "/operator-logs", previouslyOwned: true},
		{name: "empty operator value", value: ""},
		{name: "malformed operator value", value: 7},
		{name: "explicit config does not adopt operator value", value: "/operator-logs", explicit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			store := filepath.Join(home, ".claude")
			logDir := filepath.Join(home, ".local", "state", "pfm", "plugin-logs")
			value := tc.value
			if value == "{default}" {
				value = logDir
			}
			raw, err := json.Marshal(map[string]any{"env": map[string]any{claudelaunch.PluginLogDirEnv: value}})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(store, "settings.json")
			writeFixture(t, path, string(raw))
			inst := &engine{
				options: Options{
					Home:                      home,
					ConfigDir:                 store,
					ClaudePluginsFromCheckout: true,
					Stdout:                    &bytes.Buffer{},
				},
				managedRoot: managedRootForHome(home),
				apply:       true,
			}
			if tc.explicit {
				inst.options.ClaudeEnv = map[string]string{
					claudelaunch.PluginLogDirEnv: filepath.Join(home, "configured-logs"),
				}
			}
			if tc.previouslyOwned {
				if err := writeClaudeEnvOwnership(inst.managedRoot, claudeEnvOwnership{
					Version:      1,
					PluginLogDir: logDir,
					Files:        map[string]map[string]string{path: {claudelaunch.PluginLogDirEnv: logDir}},
				}); err != nil {
					t.Fatal(err)
				}
			}
			for _, phase := range []string{"install", "reinstall", "release", "uninstall"} {
				if phase == "release" {
					inst.options.ClaudePluginsFromCheckout = false
				}
				if err := inst.ensureClaudeEnv(phase == "uninstall"); err != nil {
					t.Fatal(err)
				}
				if got := readFixture(t, path); got != string(raw) {
					t.Fatalf("%s overwrote operator PLUGIN_LOG_DIR: %s, want %s", phase, got, raw)
				}
				ledger, err := readClaudeEnvOwnership(inst.managedRoot)
				if err != nil || len(ledger.Files) != 0 {
					t.Fatalf("%s adopted operator PLUGIN_LOG_DIR: %+v, %v", phase, ledger, err)
				}
			}
		})
	}

	home := t.TempDir()
	store, first, second := filepath.Join(
		home,
		".claude",
	), filepath.Join(
		home,
		"account-one",
	), filepath.Join(
		home,
		"account-two",
	)
	writeFixture(t, filepath.Join(store, "settings.json"), `{"env":{"OTHER":"keep"}}`)
	if err := os.MkdirAll(first, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(store, "settings.json"), filepath.Join(first, "settings.json")); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	inst := &engine{
		options: Options{
			Home:                      home,
			ConfigDir:                 store,
			PrimaryConfigDir:          first,
			RosterConfigDirs:          []string{first, second},
			ClaudePluginsFromCheckout: true,
			Stdout:                    &output,
		},
		managedRoot: managedRootForHome(home),
		apply:       true,
	}
	if err := inst.ensureClaudeEnv(false); err != nil {
		t.Fatal(err)
	}
	var shared string
	for _, setting := range claudelaunch.ReadPluginLogEnv([]string{store, first, second}) {
		if setting.Err != nil || setting.Absent || !filepath.IsAbs(setting.Value) {
			t.Fatalf("alpha install left log env unset: %+v", setting)
		}
		if shared != "" && shared != setting.Value {
			t.Fatalf("unshared log roots %s, %s", shared, setting.Value)
		}
		shared = setting.Value
	}
	if info, err := os.Stat(shared); err != nil || !info.IsDir() {
		t.Fatalf("log folder unusable: %v, %v", info, err)
	}
	ledger, err := readClaudeEnvOwnership(inst.managedRoot)
	if err != nil || len(ledger.Files) != 2 {
		t.Fatalf("log ownership missing: %+v, %v", ledger, err)
	}
	if gaps, err := ClaudeEnvGaps(inst.managedRoot, inst.claudeEnvTarget(), nil); err != nil || len(gaps) != 0 {
		t.Fatalf("generated log env is spuriously stale: %v, %v", gaps, err)
	}
	output.Reset()
	if err := inst.ensureClaudeEnv(false); err != nil || strings.Contains(output.String(), "  change  ") {
		t.Fatalf("unchanged log env re-applied: %v, %s", err, output.String())
	}
	inst.options.ClaudePluginsFromCheckout = false
	if err := inst.ensureClaudeEnv(false); err != nil {
		t.Fatal(err)
	}
	for _, setting := range claudelaunch.ReadPluginLogEnv([]string{store, first, second}) {
		if setting.Err != nil || !setting.Absent {
			t.Fatalf("release kept alpha log key: %+v", setting)
		}
	}
	inst.options.ClaudePluginsFromCheckout = true
	if err := inst.ensureClaudeEnv(false); err != nil {
		t.Fatal(err)
	}
	inst.options.ClaudeEnv = map[string]string{claudelaunch.PluginLogDirEnv: filepath.Join(home, "chosen-logs")}
	if gaps, err := ClaudeEnvGaps(
		inst.managedRoot,
		inst.claudeEnvTarget(),
		inst.options.ClaudeEnv,
	); err != nil ||
		len(gaps) != 2 {
		t.Fatalf("changed explicit log policy was hidden by the installed ledger: %v, %v", gaps, err)
	} else {
		for _, gap := range gaps {
			if !strings.Contains(gap.Problem, inst.options.ClaudeEnv[claudelaunch.PluginLogDirEnv]) {
				t.Fatalf("gap does not name the current source policy: %s", gap.Problem)
			}
		}
	}
	if err := inst.ensureClaudeEnv(false); err != nil {
		t.Fatal(err)
	}
	for _, setting := range claudelaunch.ReadPluginLogEnv([]string{store, first, second}) {
		if setting.Value != inst.options.ClaudeEnv[claudelaunch.PluginLogDirEnv] {
			t.Fatalf("explicit log root ignored: %+v", setting)
		}
	}
	chosen := inst.options.ClaudeEnv[claudelaunch.PluginLogDirEnv]
	inst.options.ClaudeEnv[claudelaunch.PluginLogDirEnv] = "relative-logs"
	inst.options.ClaudeEnv[envKey] = "1"
	if err := inst.ensureClaudeEnv(false); err == nil ||
		err.Error() != claudelaunch.PluginLogDirEnv+` must be absolute: "relative-logs"` {
		t.Fatalf("invalid log root accepted: %v", err)
	}
	// The bad log root costs its own key alone: the earlier value stays and
	// every other claude.env key still lands.
	for _, setting := range claudelaunch.ReadPluginLogEnv([]string{store, first, second}) {
		if setting.Value != chosen {
			t.Fatalf("invalid log root dropped the earlier value %s: %+v", chosen, setting)
		}
	}
	if got := readFixture(t, inst.claudeEnvTarget()); !strings.Contains(got, `"`+envKey+`": "1"`) {
		t.Fatalf("invalid log root blocked the other claude.env keys in %s:\n%s", inst.claudeEnvTarget(), got)
	}
	delete(inst.options.ClaudeEnv, envKey)
	if err := inst.ensureClaudeEnv(true); err != nil {
		t.Fatal(err)
	}
	for _, setting := range claudelaunch.ReadPluginLogEnv([]string{store, first, second}) {
		if setting.Err != nil || !setting.Absent {
			t.Fatalf("uninstall kept owned log key: %+v", setting)
		}
	}
	if got := readFixture(t, filepath.Join(store, "settings.json")); !strings.Contains(got, "keep") {
		t.Fatalf("unowned env lost: %s", got)
	}
}
