package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// harvesterHost is a host with harvester installed and enabled in Claude Code, and both other engines present.
type harvesterHost struct {
	t                                 *testing.T
	home, settings, codex, open, link string
	runner                            *deps.FakeRunner
}

func newHarvesterHost(t *testing.T) *harvesterHost {
	t.Helper()
	home := t.TempDir()
	host := &harvesterHost{
		t: t, home: home,
		settings: filepath.Join(home, ".claude", "settings.json"),
		codex:    filepath.Join(home, ".codex", "config.toml"),
		open:     filepath.Join(home, ".config", "opencode", "opencode.jsonc"),
		link:     filepath.Join(home, ".local", "share", "harvester", "bin", "harvester"),
		runner:   &deps.FakeRunner{},
	}
	host.enable(`{"enabledPlugins":{"harvester@professor":true}}`)
	plugin := filepath.Join(home, "cache", "harvester")
	writeFixture(
		t,
		filepath.Join(plugin, "mcp.json"),
		`{"mcpServers":{"harvester":{"command":"./libexec/harvester","args":["mcp"],"env_vars":["HARVESTER_HOME","HTTPS_PROXY"]}}}`,
	)
	writeFixture(t, filepath.Join(home, ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"harvester@professor":[{"scope":"user","installPath":"`+plugin+`","version":"1.0"}]}}`)
	host.runner.ScriptLookPath("codex", "/bin/codex", nil)
	host.runner.ScriptLookPath("opencode", "/bin/opencode", nil)
	host.binary()
	return host
}

func (host *harvesterHost) enable(settings string) { writeFixture(host.t, host.settings, settings) }

// binary puts a version behind the stable link, as harvester's launcher does.
func (host *harvesterHost) binary() {
	host.t.Helper()
	writeFixture(host.t, filepath.Join(filepath.Dir(host.link), "1.0", "harvester"), "#!/bin/sh\n")
	if err := os.Symlink(filepath.Join("1.0", "harvester"), host.link); err != nil {
		host.t.Fatal(err)
	}
}

func (host *harvesterHost) wire(mode Mode) (Report, error) {
	host.t.Helper()
	run := &engine{
		options: Options{
			Mode: mode, Home: host.home, ConfigDir: filepath.Join(host.home, ".claude"),
			OpenCodeConfigPath: host.open, ProcessRunner: host.runner, Stdout: io.Discard,
			Env: &paths.MapEnv{},
		},
		apply: mode != ModeDryRun, stamp: "fixture",
		managedRoot: filepath.Join(host.home, ".local", "share", "pfm", "install"),
	}
	err := errors.Join(append([]error{run.wireMCP()}, run.deferred...)...)
	return run.report, err
}

func (host *harvesterHost) mustWire(mode Mode) Report {
	host.t.Helper()
	report, err := host.wire(mode)
	if err != nil {
		host.t.Fatal(err)
	}
	return report
}

// codexTable is the lines of the Codex config's harvester table, "" without one.
func (host *harvesterHost) codexTable() string {
	host.t.Helper()
	raw, err := os.ReadFile(host.codex)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		host.t.Fatal(err)
	}
	_, table, found := strings.Cut(string(raw), "[mcp_servers.harvester]\n")
	if !found {
		return ""
	}
	table, _, _ = strings.Cut(table, mcpFenceEnd)
	return table
}

// openEntry is the OpenCode config's mcp.harvester, nil without one.
func (host *harvesterHost) openEntry() any {
	host.t.Helper()
	raw, err := os.ReadFile(host.open)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		host.t.Fatal(err)
	}
	document, err := decodeJSONCObject(raw)
	if err != nil {
		host.t.Fatal(err)
	}
	servers, _ := document["mcp"].(map[string]any)
	return servers["harvester"]
}

func (host *harvesterHost) wantTable() string {
	return `command = "` + host.link + "\"\nargs = [\"mcp\"]\nenv_vars = [\"HARVESTER_HOME\", \"HTTPS_PROXY\"]\n"
}

func (host *harvesterHost) wantEntry() any {
	return map[string]any{"type": "local", "command": []any{host.link, "mcp"}, "enabled": true}
}

func (host *harvesterHost) want(step string, codex, open bool) {
	host.t.Helper()
	table, entry := "", any(nil)
	if codex {
		table = host.wantTable()
	}
	if open {
		entry = host.wantEntry()
	}
	if got := host.codexTable(); got != table {
		host.t.Errorf("%s: Codex harvester table = %q, want %q", step, got, table)
	}
	if got := host.openEntry(); !reflect.DeepEqual(got, entry) {
		host.t.Errorf("%s: OpenCode mcp.harvester = %v, want %v", step, got, entry)
	}
}

// An enabled harvester reaches both engines once; a disabled or uninstalled one, and an uninstall of pfm,
// take back what pfm wrote.
func TestHarvesterMCPFollowsClaude(t *testing.T) {
	t.Parallel()
	for name, gone := range map[string]func(*harvesterHost){
		"disabled":      func(h *harvesterHost) { h.enable(`{"enabledPlugins":{"harvester@professor":false}}`) },
		"uninstalled":   func(h *harvesterHost) { h.enable(`{}`) },
		"pfm uninstall": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			host := newHarvesterHost(t)
			writeFixture(t, host.open, "{\n  // mine\n  \"mcp\": {\"mine\": {\"type\": \"local\"}}\n}\n")
			host.mustWire(ModeDryRun)
			host.want("a plan", false, false)
			host.mustWire(ModeApply)
			host.want("an install", true, true)
			codex, open := readFixture(t, host.codex), readFixture(t, host.open)
			if report := host.mustWire(ModeApply); report.Changed != 0 ||
				readFixture(t, host.codex) != codex || readFixture(t, host.open) != open {
				t.Errorf("a second install changed %d things", report.Changed)
			}
			mode := ModeApply
			if gone == nil {
				mode = ModeUninstall
			} else {
				gone(host)
			}
			host.mustWire(mode)
			host.want("after "+name, false, false)
			if got := readFixture(t, host.open); !strings.Contains(got, "// mine") || !strings.Contains(got, `"mine"`) {
				t.Errorf("the user's own lines are gone:\n%s", got)
			}
		})
	}
}

func TestHarvesterMCPEngineAndSourceState(t *testing.T) {
	t.Parallel()
	absent := func(h *harvesterHost) {
		h.runner = &deps.FakeRunner{}
		h.runner.ScriptLookPath("codex", "", exec.ErrNotFound)
		h.runner.ScriptLookPath("opencode", "", exec.ErrNotFound)
	}
	unlink := func(h *harvesterHost) {
		if err := os.Remove(h.link); err != nil {
			h.t.Fatal(err)
		}
	}
	launcher := func(h *harvesterHost, fail bool) {
		path := filepath.Join(h.home, "cache", "harvester", "libexec", "harvester")
		h.runner.Handle([]string{path, "version"}, func(context.Context, deps.RunCall) (deps.RunResult, error) {
			if fail {
				return deps.RunResult{ExitCode: 1, Stderr: []byte("download failed")}, nil
			}
			h.binary()
			return deps.RunResult{}, nil
		})
	}
	for _, row := range []struct {
		name        string
		before      func(*harvesterHost)
		codex, open bool
		err         string
	}{
		{name: "no engine", before: absent},
		{name: "no engine binary, but their state", before: func(h *harvesterHost) {
			absent(h)
			writeFixture(h.t, filepath.Join(h.home, ".codex", "auth.json"), "{}")
			writeFixture(h.t, filepath.Join(h.home, ".local", "share", "opencode", "auth.json"), "{}")
		}, codex: true, open: true},
		{name: "another marketplace", before: func(h *harvesterHost) {
			h.enable(`{"enabledPlugins":{"harvester@harvester":true}}`)
			record := filepath.Join(h.home, ".claude", "plugins", "installed_plugins.json")
			writeFixture(h.t, record,
				strings.Replace(readFixture(h.t, record), "harvester@professor", "harvester@harvester", 1))
		}, codex: true, open: true},
		{name: "a plugin named like it", before: func(h *harvesterHost) {
			h.enable(`{"enabledPlugins":{"harvester-remote@x":true}}`)
		}},
		{name: "enabled, not installed", before: func(h *harvesterHost) {
			writeFixture(h.t, filepath.Join(h.home, ".claude", "plugins", "installed_plugins.json"), `{"plugins":{}}`)
		}},
		{name: "no binary yet", before: func(h *harvesterHost) { unlink(h); launcher(h, false) }, codex: true, open: true},
		{
			name: "the launcher fails", before: func(h *harvesterHost) { unlink(h); launcher(h, true) },
			err: "download failed",
		},
		{name: "settings unreadable", before: func(h *harvesterHost) { h.enable("{") }, err: "settings.json"},
		{
			name:   "OpenCode config broken",
			before: func(h *harvesterHost) { writeFixture(h.t, h.open, "{") }, codex: true, err: "opencode.jsonc",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			host := newHarvesterHost(t)
			row.before(host)
			_, err := host.wire(ModeApply)
			if (err != nil) != (row.err != "") || (err != nil && !strings.Contains(err.Error(), row.err)) {
				t.Errorf("error = %v, want one naming %q", err, row.err)
			}
			if row.name == "OpenCode config broken" {
				if got := host.codexTable(); got != host.wantTable() {
					t.Errorf("Codex table = %q", got)
				}
				return
			}
			host.want(row.name, row.codex, row.open)
		})
	}
}

// What cannot be read keeps what pfm wrote: "could not look" is not "disabled".
func TestHarvesterMCPKeepsItsEntriesWhenItCannotLook(t *testing.T) {
	t.Parallel()
	host := newHarvesterHost(t)
	host.mustWire(ModeApply)
	host.enable("{")
	if _, err := host.wire(ModeApply); err == nil {
		t.Error("an unreadable settings.json passed")
	}
	host.want("after an unreadable settings.json", true, true)
}
