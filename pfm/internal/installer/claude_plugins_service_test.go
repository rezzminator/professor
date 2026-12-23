package installer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
)

func testSHA256(body string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(body))) }

// writeHarvesterSums lists body as the released 0.6.0 binary of this host in the
// plugin installed at plugin.
func writeHarvesterSums(t *testing.T, plugin, body string) {
	t.Helper()
	goos, goarch := paths.Platform()
	writeFixture(t, filepath.Join(plugin, "libexec", "SHA256SUMS"),
		testSHA256(body)+"  harvester_0.6.0_"+goos+"_"+goarch+"\n")
}

// writeHarvesterCheckout lays out the harvester repository at version 0.6.0.
func writeHarvesterCheckout(t *testing.T, root string) {
	t.Helper()
	plugin := filepath.Join(root, "harvester", "plugins", "harvester")
	writeFixture(t, filepath.Join(root, "harvester", "go.mod"), "module example.com/harvester\n")
	writeFixture(t, filepath.Join(plugin, ".claude-plugin", "plugin.json"), `{"name":"harvester","version":"0.6.0"}`)
	writeFixture(t, filepath.Join(plugin, "libexec", "harvester"), "#!/bin/sh\n")
}

// TestEnsureClaudePluginsSwapsTheCheckoutService: a checkout install puts the
// built binary behind the stable link before the copy is refreshed and swaps
// the running daemon; a second one, nothing changed, restarts nothing; a new
// build of the same version swaps again.
func TestEnsureClaudePluginsSwapsTheCheckoutService(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	root, harvesterHome := t.TempDir(), filepath.Join(t.TempDir(), "harvester")
	writeHarvesterCheckout(t, root)
	runner := &harvesterRunner{daemon: &fakeDaemon{version: "0.5.4"}}
	copied := false
	mirror := filepath.Join(home, ".local", "share", "professor-dev", "plugins", "harvester")
	runner.onBuild = func() { _, err := os.Stat(mirror); copied = err == nil }
	simulateClaude(t, &runner.pluginRunner)
	installed := filepath.Join(harvesterHome, "bin", "0.6.0", "harvester")
	for index, pass := range []struct{ build, daemonLine, binaryLine string }{
		{
			"one", "  change  harvester daemon runs 0.6.0 (pid 7), swapped in for 0.5.4: calls in flight finish on the old daemon\n",
			"  change  point " + filepath.Join(harvesterHome, "bin", "harvester") + " at 0.6.0/harvester\n",
		},
		{
			"one", "  ok      harvester daemon runs 0.6.0 (pid 7), the build installed\n",
			"  ok      harvester binary " + installed + " matches the build of " + filepath.Join(root, "harvester") + "\n",
		},
		{
			"two", "  change  harvester daemon runs 0.6.0 (pid 7), swapped in for 0.6.0: calls in flight finish on the old daemon\n",
			"  change  place harvester 0.6.0 built from " + filepath.Join(root, "harvester") + " at " + installed +
				", the binary there kept as " + installed + ".prev\n",
		},
	} {
		runner.output = pass.build
		var out bytes.Buffer
		inst := pluginEngine(home, binary, first, second, runner, &out, true)
		inst.options.ClaudePluginsFromCheckout, inst.options.ClaudePluginCheckoutRoot = true, root
		inst.options.ClaudePlugins = bareList("harvester")
		inst.options.ClaudeEnv = map[string]string{"HARVESTER_HOME": harvesterHome}
		if err := inst.ensureClaudePlugins(context.Background()); err != nil {
			t.Fatalf("pass %d: %v\n%s", index, err, out.String())
		}
		if index == 0 && copied {
			t.Fatal("the copy was refreshed before the build")
		}
		for _, line := range []string{pass.daemonLine, pass.binaryLine} {
			if !strings.Contains(out.String(), line) {
				t.Fatalf("pass %d lacks %q:\n%s", index, line, out.String())
			}
		}
		if *runner.daemon != (fakeDaemon{"0.6.0", pass.build}) {
			t.Fatalf("pass %d: daemon runs %+v, want 0.6.0 of build %q", index, *runner.daemon, pass.build)
		}
	}
	for _, path := range []string{installed, filepath.Dir(installed)} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s = %v %v, want mode 0700", path, info, err)
		}
	}
	if target, err := os.Readlink(
		filepath.Join(harvesterHome, "bin", "harvester"),
	); err != nil ||
		target != "0.6.0/harvester" {
		t.Fatalf("stable link = %q %v", target, err)
	}
}

// TestEnsureClaudePluginsSwapsTheReleasedService: a release install has the
// installed plugin's own launcher put its binary in place, then swaps.
func TestEnsureClaudePluginsSwapsTheReleasedService(t *testing.T) {
	for _, test := range []struct {
		name, inPlace, wantLine string
		apply                   bool
		wantRan                 []string
		keeps                   bool // the launcher runs any binary already in place
	}{
		{"none in place", "", "  change  released harvester 0.6.0 installed at ", true, []string{"version", "replace-daemon --json", "status --json"}, false},
		{"a local build in place", "local", "  change  released harvester 0.6.0 installed at ", true, []string{"version", "replace-daemon --json", "status --json"}, false},
		{"the release in place", "release", "  ok      harvester binary ", true, []string{"version", "replace-daemon --json", "status --json"}, false},
		{"a preview runs nothing", "local", "  change  replace a running harvester daemon that is not the build this install puts in place\n", false, nil, false},
		{"a local build an older launcher keeps", "local", " is not the released harvester 0.6.0, and that release's launcher keeps a binary already in place — run rm ", true, []string{"version"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			harvesterHome := filepath.Join(t.TempDir(), "harvester")
			if test.inPlace != "" {
				writeFixture(t, filepath.Join(harvesterHome, "bin", "0.6.0", "harvester"), test.inPlace)
			}
			runner := &harvesterRunner{released: "release", daemon: &fakeDaemon{version: "0.5.4"}}
			if test.keeps {
				runner.released = test.inPlace
			}
			simulateClaude(t, &runner.pluginRunner)
			simulate := runner.onRun
			runner.onRun = func(configDir, argv string) {
				simulate(configDir, argv)
				plugin := filepath.Join(configDir, "plugins", "cache", ownID("harvester"))
				writeHarvesterSums(t, plugin, "release")
				writeFixture(
					t,
					filepath.Join(plugin, ".claude-plugin", "plugin.json"),
					`{"name":"harvester","version":"0.6.0"}`,
				)
			}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, test.apply)
			inst.options.ClaudePlugins = bareList("harvester")
			inst.options.ClaudeEnv = map[string]string{"HARVESTER_HOME": harvesterHome}
			if err := inst.ensureClaudePlugins(context.Background()); (err != nil) != test.keeps {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if !strings.Contains(out.String(), test.wantLine) || !slices.Equal(runner.ran, test.wantRan) {
				t.Fatalf("ran %q, want %q; want line %q in\n%s", runner.ran, test.wantRan, test.wantLine, out.String())
			}
			want := fakeDaemon{version: "0.5.4"}
			if test.apply && !test.keeps {
				want = fakeDaemon{"0.6.0", "release"}
			}
			if *runner.daemon != want {
				t.Fatalf("daemon runs %+v, want %+v", *runner.daemon, want)
			}
		})
	}
}

// TestEnsureClaudePluginsLeavesAnUnlistedServiceAlone: harvester installed
// from its checkout but not listed, so disabled, gets no build and no row.
func TestEnsureClaudePluginsLeavesAnUnlistedServiceAlone(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	root := t.TempDir()
	writeHarvesterCheckout(t, root)
	runner := &harvesterRunner{daemon: &fakeDaemon{version: "0.5.4"}}
	simulateClaude(t, &runner.pluginRunner)
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePluginsFromCheckout, inst.options.ClaudePluginCheckoutRoot = true, root
	inst.options.ClaudePlugins = bareList()
	inst.options.SourceRepo = writeMarketplaceClone(t, []string{"harvester"}, nil)
	if err := inst.ensureClaudePlugins(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	raw, err := os.ReadFile(filepath.Join(first, "settings.json"))
	var settings struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &settings)
	}
	if want := map[string]bool{ownID("harvester"): false}; err != nil || !maps.Equal(settings.EnabledPlugins, want) {
		t.Fatalf("enabledPlugins = %v err=%v, want %v", settings.EnabledPlugins, err, want)
	}
	if want := (fakeDaemon{version: "0.5.4"}); *runner.daemon != want {
		t.Fatalf("daemon runs %+v, want %+v left alone", *runner.daemon, want)
	}
	if len(runner.ran) != 0 || len(runner.builds) != 0 || strings.Contains(out.String(), "daemon") {
		t.Fatalf("ran %q, builds %d, printed\n%s", runner.ran, len(runner.builds), out.String())
	}
}

// TestEnsureClaudePluginsSwapsTheDaemonToTheUpdatedRelease: an enabled
// harvester behind its marketplace is updated first, and its running daemon is
// then replaced by the version just installed, though another scope's update failed.
func TestEnsureClaudePluginsSwapsTheDaemonToTheUpdatedRelease(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	harvesterHome := filepath.Join(t.TempDir(), "harvester")
	writeFixture(t, filepath.Join(first, "settings.json"), `{"enabledPlugins":{"harvester@professor":true}}`)
	writeCacheRecord(t, first, ownID("harvester"), cacheFixtureEntry{
		scope: "user", version: "0.5.4",
		files: map[string]string{".claude-plugin/plugin.json": `{"name":"harvester","version":"0.5.4"}`},
	}, cacheFixtureEntry{scope: "project", projectPath: filepath.Join(home, "deleted"), version: "0.5.4"})
	writeReleaseMarketplace(t, home, first, "0.6.0", map[string]string{"harvester": `"./plugins/harvester"`})
	writeHarvesterSums(t, filepath.Join(home, ".local", "share", "professor-dev", "plugins", "harvester"), "release")
	runner := &harvesterRunner{released: "release", daemon: &fakeDaemon{version: "0.5.4"}}
	simulateClaudeUpdate(t, &runner.pluginRunner, home)
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = bareList("harvester")
	inst.options.ClaudeEnv = map[string]string{"HARVESTER_HOME": harvesterHome}
	if err := inst.ensureClaudePlugins(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "scope project") {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if want := (fakeDaemon{"0.6.0", "release"}); *runner.daemon != want {
		t.Fatalf("daemon runs %+v, want %+v\n%s", *runner.daemon, want, out.String())
	}
}
