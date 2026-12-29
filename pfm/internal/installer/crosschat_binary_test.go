package installer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// launcherRunner is a crosschat launcher: it puts the plugin's version in its slot and moves the stable
// link, keeping a binary already there, or fails as a download does.
type launcherRunner struct {
	pluginRunner
	t        *testing.T
	version  string
	failure  string
	launched []string
	// movesTo is the plugin.json a plugin update writes just before the launcher reads it.
	movesTo string
}

func (runner *launcherRunner) Run(ctx context.Context, argv []string, options deps.RunOptions) (deps.RunResult, error) {
	if argv[0] == "git" {
		return runner.pluginRunner.Run(ctx, argv, options)
	}
	runner.launched = append(runner.launched, strings.Join(argv, " "))
	if runner.failure != "" {
		return deps.RunResult{ExitCode: 1, Stderr: []byte(runner.failure)}, nil
	}
	root := ""
	for _, entry := range options.Env {
		if value, ok := strings.CutPrefix(entry, "CROSSCHAT_HOME="); ok {
			root = value
		}
	}
	if runner.movesTo != "" {
		writeFixture(runner.t, filepath.Join(filepath.Dir(argv[0]), "..", ".claude-plugin", "plugin.json"),
			`{"name":"crosschat","version":"`+runner.movesTo+`"}`)
		runner.version = runner.movesTo
	}
	slot := filepath.Join(root, "bin", runner.version, "crosschat")
	if paths.ExecutableFile(slot) != nil {
		must(runner.t, os.MkdirAll(filepath.Dir(slot), 0o700))
		writeExecutable(runner.t, slot)
	}
	link := filepath.Join(root, "bin", "crosschat")
	_ = os.Remove(link)
	must(runner.t, os.Symlink(runner.version+"/crosschat", link))
	return deps.RunResult{}, nil
}

func TestInstallPutsCrosschatsBinaryInPlace(t *testing.T) {
	const download = "crosschat: binary unavailable: download failed for crosschat_1.2.3_linux_amd64\n"
	for _, test := range []struct {
		name      string
		installed bool   // Claude Code holds the plugin
		clone     bool   // the clone holds its checkout
		submodule bool   // the clone registers it as a submodule nobody initialised
		older     bool   // the link names an older version
		slot      bool   // the version's slot is already filled
		envBin    string // $CROSSCHAT_BIN
		failure   string
		preview   bool
		launched  string // the launcher run: installed, clone or none
		link      string
		says      string
		fails     bool
		git       bool
		noClone   bool // no Professor clone on the host
		movesTo   string
	}{
		{
			name: "a first install", installed: true, clone: true, launched: "installed", link: "1.2.3/crosschat",
			says: "change  put crosschat 1.2.3's binary at ",
		},
		{
			name: "a plugin that moves on while its launcher runs", installed: true, movesTo: "1.2.4",
			launched: "installed", link: "1.2.4/crosschat", says: "change  put",
		},
		{name: "an older link", installed: true, older: true, launched: "installed", link: "1.2.3/crosschat", says: "change  put"},
		{name: "the build in the slot", installed: true, slot: true, launched: "none", link: "1.2.3/crosschat", says: "ok      crosschat 1.2.3 "},
		{name: "a preview", installed: true, preview: true, older: true, launched: "none", link: "1.0.0/crosschat", says: "change  put"},
		{
			name: "a download that fails", installed: true, failure: download, launched: "installed", fails: true,
			says: "download failed for crosschat_1.2.3_linux_amd64\" — fix: run pfm install --yes once github.com is reachable",
		},
		{name: "CROSSCHAT_BIN", installed: true, envBin: "/elsewhere/crosschat", launched: "none", says: "ok      CROSSCHAT_BIN"},
		{name: "no Claude Code", clone: true, launched: "clone", link: "1.2.3/crosschat", says: "change  put"},
		{
			name: "a submodule nobody initialised", submodule: true, launched: "none", fails: true, git: true,
			says: "submodule update --init -- plugins/crosschat",
		},
		{name: "no source at all", launched: "none", fails: true, says: "FAIL    crosschat"},
		{
			name: "no clone at all", noClone: true, launched: "none", fails: true,
			says: "— fix: install Claude Code, then pfm install --yes",
		},
		{name: "no source, a preview", preview: true, launched: "none", says: "change  put"},
		{name: "no source, a binary", slot: true, launched: "none", link: "1.2.3/crosschat", says: "ok      "},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			clone := t.TempDir()
			source := filepath.Join(clone, "plugins", "crosschat", "plugins", "crosschat")
			installPath := filepath.Join(first, "plugins", "cache", "crosschat@professor")
			plugin := func(dir string) {
				writeFixture(
					t,
					filepath.Join(dir, ".claude-plugin", "plugin.json"),
					`{"name":"crosschat","version":"1.2.3"}`,
				)
				writeFixture(t, filepath.Join(dir, "libexec", "crosschat"), "#!/bin/sh\n")
			}
			if test.installed {
				plugin(installPath)
				writeJSONFile(t, filepath.Join(first, "plugins", "installed_plugins.json"), map[string]any{
					"version": 2, "plugins": map[string]any{"crosschat@professor": []any{
						map[string]any{"scope": "user", "installPath": installPath, "version": "1.2.3"},
					}},
				})
			}
			if test.clone {
				plugin(source)
			}
			if test.submodule {
				writeFixture(t, filepath.Join(clone, ".gitmodules"), "[submodule \"x\"]\n\tpath = plugins/crosschat\n")
			}
			root := filepath.Join(home, ".local", "share", "crosschat")
			link := filepath.Join(root, "bin", "crosschat")
			place := func(version string) {
				slot := filepath.Join(root, "bin", version, "crosschat")
				makeDirs(t, filepath.Dir(slot))
				writeExecutable(t, slot)
				must(t, os.Symlink(version+"/crosschat", link))
			}
			if test.older {
				place("1.0.0")
			}
			if test.slot {
				place("1.2.3")
			}
			runner := &launcherRunner{t: t, version: "1.2.3", failure: test.failure, movesTo: test.movesTo}
			var out strings.Builder
			inst := pluginEngine(home, binary, first, second, runner, nil, !test.preview)
			inst.options.Stdout = &out
			inst.options.SourceRepo = clone
			if test.noClone {
				inst.options.SourceRepo = filepath.Join(clone, "absent")
			}
			inst.options.Crosschat = &CrosschatWiring{}
			inst.options.Env = &paths.MapEnv{HomeDir: home, Values: map[string]string{"CROSSCHAT_BIN": test.envBin}}

			err := inst.ensureCrosschatBinary(context.Background())

			if (err != nil) != test.fails {
				t.Fatalf("error %v, want failure %v\n%s", err, test.fails, out.String())
			}
			if !strings.Contains(out.String(), test.says) {
				t.Errorf("says %q, want %q in it", out.String(), test.says)
			}
			if test.fails && strings.Count(out.String(), "FAIL") != 1 {
				t.Errorf("want one FAIL line:\n%s", out.String())
			}
			want := []string(nil)
			switch test.launched {
			case "installed":
				want = []string{filepath.Join(installPath, "libexec", "crosschat") + " version"}
			case "clone":
				want = []string{filepath.Join(source, "libexec", "crosschat") + " version"}
			}
			if !slices.Equal(runner.launched, want) {
				t.Errorf("launched %q, want %q", runner.launched, want)
			}
			if got, _ := os.Readlink(link); got != test.link {
				t.Errorf("the stable link names %q, want %q", got, test.link)
			}
			git := slices.ContainsFunc(runner.calls, func(call pluginCall) bool {
				return call.argv == "-C "+clone+" submodule update --init -- plugins/crosschat"
			})
			if git != test.git {
				t.Errorf("submodule initialised %v, want %v: %v", git, test.git, runner.calls)
			}
		})
	}
}
