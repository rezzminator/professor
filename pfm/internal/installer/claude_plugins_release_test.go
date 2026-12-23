package installer

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
)

// writeReleaseMarketplace records the professor marketplace of configDir at
// the folder simulateClaudeUpdate copies from, holding each name at version;
// listed is each entry's source, a path one readable on disk.
func writeReleaseMarketplace(t *testing.T, home, configDir, version string, listed map[string]string) {
	t.Helper()
	root := filepath.Join(home, ".local", "share", "professor-dev")
	entries := make([]string, 0, len(listed))
	for name, source := range listed {
		writeFixture(t, filepath.Join(root, "plugins", name, ".claude-plugin", "plugin.json"),
			`{"name":"`+name+`","version":"`+version+`"}`)
		entries = append(entries, `{"name":"`+name+`","source":`+source+`}`)
	}
	writeFixture(t, filepath.Join(root, ".claude-plugin", "marketplace.json"),
		`{"name":"professor","plugins":[`+strings.Join(entries, ",")+`]}`)
	writeFixture(t, filepath.Join(configDir, "plugins", "known_marketplaces.json"),
		`{"professor":{"source":{"source":"github","repo":"rezzminator/professor"},"installLocation":"`+root+`"}}`)
}

func TestEnsureClaudePluginsUpdatesReleasedPlugins(t *testing.T) {
	const (
		refresh     = "plugin marketplace update professor"
		userUpdate  = "plugin update thinking-harder@professor --scope user -y"
		scopeUpdate = "plugin update thinking-harder@professor --scope project -y"
		gitSource   = `{"source":"git-subdir","url":"https://example.invalid/x.git","path":"p"}`
		pathSource  = `"./plugins/thinking-harder"`
	)
	for _, test := range []struct {
		name, source, listing string
		preview, noClaude     bool
		failing               string
		wantCalls             []string
		wantVersions          []string
		wantLines             []string
		wantChanged           int
		wantError             string
	}{
		{
			name: "behind in two scopes", source: pathSource, listing: "2.0.0",
			wantCalls:    []string{refresh, userUpdate, scopeUpdate},
			wantVersions: []string{"2.0.0", "2.0.0"},
			wantLines:    []string{"records version 1.0.0 (scope user), its marketplace has 2.0.0"},
			// two updates and the reload signal
			wantChanged: 3,
		},
		{
			name: "current", source: pathSource, listing: "1.0.0",
			wantCalls:    []string{refresh},
			wantVersions: []string{"1.0.0", "1.0.0"},
			wantLines:    []string{"  ok      claude plugin thinking-harder@professor installed and enabled in "},
		},
		{
			name: "unreadable version that moves", source: gitSource, listing: "2.0.0",
			wantCalls:    []string{refresh, userUpdate, scopeUpdate},
			wantVersions: []string{"2.0.0", "2.0.0"},
			wantLines:    []string{"moved it from version 1.0.0 to 2.0.0"},
			wantChanged:  3,
		},
		{
			name: "unreadable version already current", source: gitSource, listing: "1.0.0",
			wantCalls:    []string{refresh, userUpdate, scopeUpdate},
			wantVersions: []string{"1.0.0", "1.0.0"},
		},
		{
			name: "a failed refresh trusts no listing", source: pathSource, listing: "1.0.0", failing: refresh,
			wantCalls:    []string{refresh, userUpdate, scopeUpdate},
			wantVersions: []string{"1.0.0", "1.0.0"},
			wantLines:    []string{"  warn    claude plugin marketplace professor in "},
		},
		{
			name: "a preview lists the updates", source: pathSource, listing: "2.0.0", preview: true,
			wantVersions: []string{"1.0.0", "1.0.0"},
			wantLines:    []string{" " + userUpdate + ": ", " " + scopeUpdate + ": "},
			wantChanged:  2,
		},
		{
			name: "a failing update", source: pathSource, listing: "2.0.0", failing: userUpdate,
			wantCalls:    []string{refresh, userUpdate, scopeUpdate},
			wantVersions: []string{"1.0.0", "2.0.0"},
			wantLines:    []string{"  FAIL    claude plugin thinking-harder@professor in "},
			wantChanged:  3,
			wantError:    userUpdate + `: exit 1 stderr="offline" — ` + ClaudePluginRepair,
		},
		{
			name: "no claude binary to update with", source: pathSource, listing: "2.0.0", noClaude: true,
			wantVersions: []string{"1.0.0", "1.0.0"},
			wantError:    "its marketplace has 2.0.0, and the real claude binary that updates it is not resolved",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			project := t.TempDir()
			const id, unmanaged = "thinking-harder@professor", "stranger@professor"
			writeFixture(t, filepath.Join(first, "settings.json"),
				`{"enabledPlugins":{"`+id+`":true,"`+unmanaged+`":true,"off@professor":false}}`)
			old := cacheFixtureEntry{scope: "user", version: "1.0.0"}
			writeCacheRecord(t, first, id, old,
				cacheFixtureEntry{scope: "project", projectPath: project, version: "1.0.0"})
			writeReleaseMarketplace(t, home, first, test.listing, map[string]string{"thinking-harder": test.source})
			runner := &pluginRunner{}
			if test.failing != "" {
				runner.fail = map[string]string{first + " " + test.failing: "offline"}
			}
			simulateClaudeUpdate(t, runner, home)
			simulate := runner.onRun
			runner.onRun = func(configDir, argv string) {
				if argv != test.failing {
					simulate(configDir, argv)
				}
			}
			var out bytes.Buffer
			if test.noClaude {
				binary += "-absent"
			}
			inst := pluginEngine(home, binary, first, second, runner, &out, !test.preview)
			inst.options.ClaudePlugins = bareList("thinking-harder")
			err := inst.ensureClaudePlugins(context.Background())
			if (test.wantError == "") != (err == nil) ||
				err != nil && !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("error = %v, want %q\n%s", err, test.wantError, out.String())
			}
			if got := pluginArgvs(runner); !slices.Equal(got, test.wantCalls) {
				t.Fatalf("commands %q, want %q\n%s", got, test.wantCalls, out.String())
			}
			if got := cacheRecordVersions(t, first, id); !slices.Equal(got, test.wantVersions) {
				t.Fatalf("versions %q, want %q\n%s", got, test.wantVersions, out.String())
			}
			for _, line := range test.wantLines {
				if !strings.Contains(out.String(), line) {
					t.Fatalf("no %q in\n%s", line, out.String())
				}
			}
			if inst.report.Changed != test.wantChanged {
				t.Fatalf("changed = %d, want %d\n%s", inst.report.Changed, test.wantChanged, out.String())
			}
		})
	}
}

// TestEnsureClaudePluginsUpdateFailureLeavesTheRestRunning: one plugin's
// failed update is its row; the next is still updated.
func TestEnsureClaudePluginsUpdateFailureLeavesTheRestRunning(t *testing.T) {
	home, binary, first, second := pluginFixture(t)
	writeFixture(t, filepath.Join(first, "settings.json"),
		`{"enabledPlugins":{"thinking-harder@professor":true,"god-speed@professor":true}}`)
	writeInstalledPlugins(t, first, "thinking-harder@professor", "god-speed@professor")
	writeReleaseMarketplace(t, home, first, "9.0.0", map[string]string{
		"thinking-harder": `{"source":"url"}`, "god-speed": `{"source":"url"}`,
	})
	failing := "plugin update thinking-harder@professor --scope user -y"
	runner := &pluginRunner{fail: map[string]string{first + " " + failing: "timed out"}}
	var out bytes.Buffer
	inst := pluginEngine(home, binary, first, second, runner, &out, true)
	inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "thinking-harder"}, {ID: "god-speed"}}
	err := inst.ensureClaudePlugins(context.Background())
	want := []string{
		"plugin marketplace update professor", failing, "plugin update god-speed@professor --scope user -y",
	}
	if got := pluginArgvs(runner); err == nil || !slices.Equal(got, want) {
		t.Fatalf("error %v, commands %q, want %q\n%s", err, got, want, out.String())
	}
	if _, statErr := os.Stat(filepath.Join(first, "settings.json")); statErr != nil {
		t.Fatal(statErr)
	}
}

// TestEnsureClaudePluginsAcceptsNoChangedCommandForAThirdParty: only a plugin
// of ours is updated with -y; a third party's refused update is a row naming the
// command a person runs to review it, and the next plugin is still updated.
func TestEnsureClaudePluginsAcceptsNoChangedCommandForAThirdParty(t *testing.T) {
	const (
		third = "plugin update tool@elsewhere --scope user"
		own   = "plugin update thinking-harder@professor --scope user -y"
	)
	for _, test := range []struct {
		name, failing string
	}{
		{"both update", ""},
		{"a third party's command changed", third},
		{"our own update fails", own},
	} {
		t.Run(test.name, func(t *testing.T) {
			home, binary, first, second := pluginFixture(t)
			writeFixture(t, filepath.Join(first, "settings.json"),
				`{"enabledPlugins":{"tool@elsewhere":true,"thinking-harder@professor":true}}`)
			writeInstalledPlugins(t, first, "tool@elsewhere", "thinking-harder@professor")
			writeFixture(t, filepath.Join(first, "plugins", "known_marketplaces.json"),
				`{"professor":{"source":{"source":"github","repo":"rezzminator/professor"}},"elsewhere":{}}`)
			runner := &pluginRunner{}
			if test.failing != "" {
				runner.fail = map[string]string{first + " " + test.failing: "command changed"}
			}
			var out bytes.Buffer
			inst := pluginEngine(home, binary, first, second, runner, &out, true)
			inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: "tool@elsewhere"}, {ID: "thinking-harder"}}
			err := inst.ensureClaudePlugins(context.Background())
			want := []string{
				"plugin marketplace update elsewhere", third, "plugin marketplace update professor", own,
			}
			if got := pluginArgvs(runner); !slices.Equal(got, want) {
				t.Fatalf("commands %q, want %q\n%s", got, want, out.String())
			}
			review := "review it in a terminal: run CLAUDE_CONFIG_DIR=" + first + " " + binary + " " + third
			switch test.failing {
			case "":
				if err != nil {
					t.Fatalf("%v\n%s", err, out.String())
				}
			case third:
				row := "  FAIL    claude plugin tool@elsewhere in " + first + ": " + third +
					`: exit 1 stderr="command changed" — ` + review
				if err == nil || !strings.Contains(out.String(), row) {
					t.Fatalf("error %v, no row %q in\n%s", err, row, out.String())
				}
			case own:
				if err == nil || !strings.Contains(err.Error(), ClaudePluginRepair) ||
					strings.Contains(err.Error(), "review it") {
					t.Fatalf("error %v\n%s", err, out.String())
				}
			}
		})
	}
}

// A third party's plugin is updated by every install on either build, and -y
// reaches it only while the install record holds no entry of it.
func TestEnsureClaudePluginsThirdPartyOnEveryInstall(t *testing.T) {
	const (
		id      = "tool@elsewhere"
		refresh = "plugin marketplace update elsewhere"
		update  = "plugin update tool@elsewhere --scope user"
		again   = "plugin install tool@elsewhere"
		first   = "plugin install tool@elsewhere -y"
	)
	for _, test := range []struct {
		name, listing, record, failing string
		enabled                        bool
		// source is the entry's own, its marketplace not yet known; stays: an
		// update exits 0 and moves nothing.
		source      string
		stays       bool
		wantCalls   []string
		wantChanged int
	}{
		{
			name: "behind", listing: "10.0.0", record: "present", enabled: true,
			wantCalls: []string{refresh, update}, wantChanged: 2,
		},
		{
			name: "current", listing: checkoutVersion, record: "present", enabled: true,
			wantCalls: []string{refresh},
		},
		{
			name: "a changed command", listing: "10.0.0", record: "present", enabled: true, failing: update,
			wantCalls: []string{refresh, update}, wantChanged: 1,
		},
		{
			name: "disabled", listing: checkoutVersion, record: "present",
			wantCalls: []string{refresh, again}, wantChanged: 1,
		},
		{
			name: "disabled and behind", listing: "10.0.0", record: "present",
			wantCalls: []string{refresh, again, update}, wantChanged: 3,
		},
		{
			name: "still behind after its update", listing: "10.0.0", record: "present", enabled: true, stays: true,
			wantCalls: []string{refresh, update}, wantChanged: 1,
		},
		{
			name: "marketplace unknown, its source listed", listing: "10.0.0", record: "present", enabled: true, source: "elsewhere/tools",
			wantCalls: []string{"plugin marketplace add elsewhere/tools", update}, wantChanged: 3,
		},
		{
			name: "disabled, its copy gone", listing: checkoutVersion, record: "gone", failing: again,
			wantCalls: []string{refresh, again}, wantChanged: 1,
		},
		{
			name: "first install", listing: checkoutVersion,
			wantCalls: []string{refresh, first}, wantChanged: 1,
		},
	} {
		for _, checkout := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s checkout=%t", test.name, checkout), func(t *testing.T) {
				home, binary, first, second := pluginFixture(t)
				writeFixture(t, filepath.Join(first, "settings.json"),
					fmt.Sprintf(`{"enabledPlugins":{%q:%t}}`, id, test.enabled))
				if test.record != "" {
					writeInstalledPlugins(t, first, id)
				}
				if test.record == "gone" {
					if err := os.RemoveAll(filepath.Join(first, "plugins", "cache", id)); err != nil {
						t.Fatal(err)
					}
				}
				market := filepath.Join(home, ".local", "share", "elsewhere-dev")
				writeFixture(t, filepath.Join(market, "plugins", "tool", ".claude-plugin", "plugin.json"),
					`{"name":"tool","version":"`+test.listing+`"}`)
				writeFixture(t, filepath.Join(market, ".claude-plugin", "marketplace.json"),
					`{"name":"elsewhere","plugins":[{"name":"tool","source":"./plugins/tool"}]}`)
				known := `{"elsewhere":{"installLocation":"` + market + `"}}`
				if test.source != "" {
					known = `{}`
				}
				writeFixture(t, filepath.Join(first, "plugins", "known_marketplaces.json"), known)
				runner := &pluginRunner{}
				if test.failing != "" {
					runner.fail = map[string]string{first + " " + test.failing: "command changed"}
				}
				simulateClaudeUpdate(t, runner, home)
				simulate := runner.onRun
				runner.onRun = func(configDir, argv string) {
					if !test.stays && argv != test.failing && strings.HasPrefix(argv, "plugin update ") {
						simulate(configDir, argv)
					}
				}
				var out bytes.Buffer
				inst := pluginEngine(home, binary, first, second, runner, &out, true)
				inst.options.ClaudePlugins = []pfmconfig.ClaudePlugin{{ID: id, Source: test.source}}
				if checkout {
					inst.options.ClaudePluginsFromCheckout = true
					inst.options.SourceRepo = writeMarketplaceClone(t, []string{"other"}, nil)
				}
				err := inst.ensureClaudePlugins(context.Background())
				if got := pluginArgvs(runner); !slices.Equal(got, test.wantCalls) {
					t.Fatalf("commands %q, want %q\n%s", got, test.wantCalls, out.String())
				}
				if inst.report.Changed != test.wantChanged {
					t.Fatalf("changed = %d, want %d\n%s", inst.report.Changed, test.wantChanged, out.String())
				}
				signal := "signal open chats to reload plugins (tool refreshed)"
				moved := slices.Contains(test.wantCalls, update) && !test.stays && test.failing == ""
				if moved != strings.Contains(out.String(), signal) {
					t.Fatalf("reload signal named = %t, want %t\n%s", !moved, moved, out.String())
				}
				if test.stays {
					want := "still at " + checkoutVersion + " after claude plugin update — review it in a terminal: run " +
						"CLAUDE_CONFIG_DIR=" + first + " " + binary + " " + update
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("error %v, want %q\n%s", err, want, out.String())
					}
					return
				}
				if test.failing == "" {
					if err != nil {
						t.Fatalf("%v\n%s", err, out.String())
					}
					return
				}
				row := "  FAIL    claude plugin " + id + " in " + first + ": " + test.failing +
					`: exit 1 stderr="command changed" — review it in a terminal: run CLAUDE_CONFIG_DIR=` +
					first + " " + binary + " " + test.failing
				if err == nil || !strings.Contains(out.String(), row) {
					t.Fatalf("error %v, no row %q in\n%s", err, row, out.String())
				}
			})
		}
	}
}
