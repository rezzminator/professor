package installer

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/retired"
)

// TestRetireClaudePluginsDevMarketplace is install's removal of a plugin the
// retired lists retire for a successor, on a checkout host: its store records
// and cache copy, its entry and copy in the local professor marketplace, and
// its log folder with the library's archive/{date}/ under an operator's
// PLUGIN_LOG_DIR all go; another plugin's entry, copy and logs stay. Doctor
// names every trace before the step and none after it, and a second run
// changes nothing.
func TestRetireClaudePluginsDevMarketplace(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	store := filepath.Join(home, ".claude")
	dev := filepath.Join(home, ".local", "share", "professor-dev")
	ownLogs := filepath.Join(root, "own-logs")
	managed := ManagedRoot(home)
	fill := strings.NewReplacer("{store}", store, "{dev}", dev, "{ownlogs}", ownLogs)
	settingsPath := filepath.Join(store, "settings.json")
	installsPath := filepath.Join(store, "plugins", "installed_plugins.json")
	manifestPath := filepath.Join(dev, ".claude-plugin", "marketplace.json")
	writeFixture(t, settingsPath, fill.Replace(
		`{"enabledPlugins":{"cache-keep@professor":false,"flights@professor":true},"env":{"PLUGIN_LOG_DIR":"{ownlogs}"}}`,
	))
	writeFixture(t, installsPath, fill.Replace(`{"version":2,"plugins":{"cache-keep@professor":[{"scope":"user",`+
		`"installPath":"{store}/plugins/cache/professor/cache-keep/0.8.0"}]}}`))
	writeFixture(
		t,
		manifestPath,
		`{"name":"professor","plugins":[{"name":"cache-keep","source":"./plugins/cache-keep"},`+
			`{"name":"flights","source":"./plugins/flights"}]}`,
	)
	writeFixture(t, claudeEnvOwnershipPath(managed), `{"version":1,"files":{},"pluginLogDir":"`+
		filepath.Join(home, ".local", "state", "pfm", "plugin-logs")+`"}`)
	gone := []string{
		"{store}/plugins/cache/professor/cache-keep/0.8.0/seed.json", "{dev}/plugins/cache-keep/seed.json",
		"{ownlogs}/cache-keep/info.jsonl.2", "{ownlogs}/cache-keep/archive/2026-11-20/errors.jsonl",
	}
	kept := []string{"{dev}/plugins/flights/seed.json", "{ownlogs}/flights/info.jsonl"}
	for _, path := range append(append([]string{}, gone...), kept...) {
		writeFixture(t, fill.Replace(path), "{}\n")
	}
	lists := &retired.Lists{ClaudePlugins: map[string][]string{"cache-live": {"cache-keep@professor"}}}
	gaps := func() []ClaudePluginGap {
		t.Helper()
		got, gapErr := RetiredClaudePluginGaps(home, nil, lists.ClaudePluginsRetired(),
			lists.ClaudePlugins, ClaudePluginBuild{Home: home})
		if gapErr != nil {
			t.Fatalf("RetiredClaudePluginGaps error = %v, want nil", gapErr)
		}
		return got
	}
	wantGaps := []ClaudePluginGap{{
		Problem: fill.Replace("plugin cache-keep@professor is retired but still on this host: " +
			"enabledPlugins in {store}/settings.json, plugins in {store}/plugins/installed_plugins.json, " +
			"{store}/plugins/cache/professor/cache-keep/0.8.0, {store}/plugins/cache/professor/cache-keep, " +
			"plugins in {dev}/.claude-plugin/marketplace.json, {dev}/plugins/cache-keep, {ownlogs}/cache-keep"),
		Fix: "run pfm install --yes removes every trace of it",
	}}
	if got := gaps(); !reflect.DeepEqual(got, wantGaps) {
		t.Fatalf("gaps before the step = %#v\nwant %#v", got, wantGaps)
	}
	var output bytes.Buffer
	installer := &engine{apply: true, managedRoot: managed, options: Options{
		Mode: ModeApply, Home: home, ConfigDir: store, PrimaryConfigDir: store, Stdout: &output, retired: lists,
	}}
	if err := installer.retireClaudePlugins(); err != nil {
		t.Fatalf("retireClaudePlugins = %v, want nil; rows:\n%s", err, output.String())
	}
	wantRows := fill.Replace(strings.Join([]string{
		"  change  remove cache-keep@professor from enabledPlugins in {store}/settings.json",
		"  change  remove cache-keep@professor from plugins in {store}/plugins/installed_plugins.json",
		"  change  remove {store}/plugins/cache/professor/cache-keep/0.8.0",
		"  change  remove {store}/plugins/cache/professor/cache-keep",
		"  change  remove cache-keep from plugins in {dev}/.claude-plugin/marketplace.json",
		"  change  remove {dev}/plugins/cache-keep",
		"  change  remove {ownlogs}/cache-keep (logs of a retired plugin)",
	}, "\n"))
	if got := strings.TrimRight(output.String(), "\n"); got != wantRows {
		t.Fatalf("rows:\n%s\nwant:\n%s", got, wantRows)
	}
	assertRecord(t, settingsPath, fill.Replace(
		`{"enabledPlugins":{"flights@professor":true},"env":{"PLUGIN_LOG_DIR":"{ownlogs}"}}`))
	assertRecord(t, installsPath, `{"version":2,"plugins":{}}`)
	assertRecord(t, manifestPath, `{"name":"professor","plugins":[{"name":"flights","source":"./plugins/flights"}]}`)
	for _, path := range gone {
		if _, err := os.Lstat(fill.Replace(path)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s after the step: %v, want gone", fill.Replace(path), err)
		}
	}
	for _, path := range kept {
		if _, err := os.Lstat(fill.Replace(path)); err != nil {
			t.Fatalf("%s after the step: %v, want kept", fill.Replace(path), err)
		}
	}
	if got := gaps(); len(got) != 0 {
		t.Fatalf("gaps after the step = %#v, want none", got)
	}
	output.Reset()
	if err := installer.retireClaudePlugins(); err != nil || output.Len() != 0 {
		t.Fatalf("second run = %v, rows %q; want nil and none", err, output.String())
	}
}
