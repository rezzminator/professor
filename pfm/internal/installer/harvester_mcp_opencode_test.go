package installer

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A registration the user made by hand is left as it is and never doubled; another server is not harvester.
func TestHarvesterMCPLeavesTheUsersOwn(t *testing.T) {
	t.Parallel()
	const (
		codexPlugin = "[plugins.\"harvester@professor\"]\nenabled = true\n"
		codexServer = "[mcp_servers.harvester]\ncommand = \"harvester\"\nargs = [\"mcp\"]\n"
	)
	openServer := `{"mcp":{"harvester":{"type":"local","command":["harvester","mcp"]}}}`
	for _, row := range []struct {
		name, file, content string
		codex, open         bool // whether pfm registers on that engine
	}{
		{"Codex plugin", ".codex/config.toml", codexPlugin, false, true},
		{"Codex plugin off", ".codex/config.toml", "[plugins.\"harvester@professor\"]\nenabled = false\n", true, true},
		{"Codex server", ".codex/config.toml", codexServer, false, true},
		{"OpenCode server", ".config/opencode/opencode.jsonc", openServer, true, false},
		{"OpenCode server in opencode.json", ".config/opencode/opencode.json", openServer, true, false},
		{
			"OpenCode plugin folder", ".config/opencode/opencode.jsonc",
			`{"plugin":["file:///src/harvester/plugins/harvester"]}`, true, false,
		},
		{
			"OpenCode plugin file with options", ".config/opencode/opencode.json",
			`{"plugin":[["/src/harvester/plugins/harvester/opencode.js",{}]]}`, true, false,
		},
		{
			"unrelated servers and plugins", ".config/opencode/opencode.json",
			`{"mcp":{"harvester-remote":{"type":"remote"}},"plugin":["file:///src/harvester-remote","harvester-notify"]}`,
			true, true,
		},
		{
			"unrelated Codex server", ".codex/config.toml",
			"[mcp_servers.harvester-remote]\nurl = \"https://example.invalid\"\n", true, true,
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			host := newHarvesterHost(t)
			path := filepath.Join(host.home, row.file)
			writeFixture(t, path, row.content)
			host.mustWire(ModeApply)
			table, entry := host.codexTable(), host.openEntry()
			if got := table == host.wantTable(); got != row.codex {
				t.Errorf("pfm's Codex table written = %v, want %v (table %q)", got, row.codex, table)
			}
			if got := reflect.DeepEqual(entry, host.wantEntry()); got != row.open {
				t.Errorf("pfm's OpenCode entry written = %v, want %v (entry %v)", got, row.open, entry)
			}
			host.enable(`{}`)
			host.mustWire(ModeApply)
			if got := readFixture(t, path); !strings.Contains(got, strings.TrimSpace(row.content)) &&
				!sameJSONText(t, got, row.content) {
				t.Errorf("after disabling, the user's %s is\n%s\nwant it holding\n%s", row.file, got, row.content)
			}
		})
	}
}

// sameJSONText reports whether every key of want stands unchanged in the JSONC got.
func sameJSONText(t *testing.T, got, want string) bool {
	t.Helper()
	var wanted map[string]any
	if json.Unmarshal([]byte(want), &wanted) != nil {
		return false
	}
	document, err := decodeJSONCObject([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range wanted {
		if servers, ok := value.(map[string]any); ok {
			current, _ := document[key].(map[string]any)
			for name, server := range servers {
				if !sameJSONValue(current[name], server) {
					return false
				}
			}
		} else if !sameJSONValue(document[key], value) {
			return false
		}
	}
	return true
}

// A hand registration added after pfm's own takes its place.
func TestHarvesterMCPYieldsToALaterHandRegistration(t *testing.T) {
	t.Parallel()
	host := newHarvesterHost(t)
	host.mustWire(ModeApply)
	writeFixture(t, host.codex, readFixture(t, host.codex)+"\n[plugins.\"harvester@professor\"]\nenabled = true\n")
	writeFixture(t, filepath.Join(filepath.Dir(host.open), "opencode.json"), `{"plugin":["file:///x/harvester"]}`)
	host.mustWire(ModeApply)
	host.want("after the user's own", false, false)
}

// With harvester disabled, a broken OpenCode file pfm has nothing to write to stops nothing.
func TestHarvesterMCPDisabledReadsNoOtherOpenCodeFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	config := filepath.Join(home, "opencode", "opencode.json")
	writeFixture(t, config, "{}\n")
	writeFixture(t, filepath.Join(home, "opencode", "config.json"), "{broken")
	installer := &engine{options: Options{Home: home, OpenCodeConfigPath: config}, managedRoot: t.TempDir()}
	if err := installer.wireOpenCodeHarvester(harvesterServer{}); err != nil {
		t.Fatalf("wireOpenCodeHarvester(disabled) = %v", err)
	}
	if err := installer.wireOpenCodeHarvester(harvesterServer{enabled: true}); err == nil {
		t.Fatal("wireOpenCodeHarvester(enabled) = nil, want the broken file named")
	}
}
