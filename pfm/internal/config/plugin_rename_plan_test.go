package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// TestRenamedClaudePlugins: the planned list renames as the file does, the
// successor listed once.
func TestRenamedClaudePlugins(t *testing.T) {
	got := RenamedClaudePlugins([]ClaudePlugin{
		{ID: "forward-compaction"}, {ID: "flights"}, {ID: "handoff-compaction"}, {ID: "forward-compaction@other"},
	}, testRenames.Names)
	want := []ClaudePlugin{{ID: "flights"}, {ID: "handoff-compaction"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RenamedClaudePlugins = %v, want %v", got, want)
	}
}

// TestRenamedClaudePluginsMatchesTheFile: for a list naming the successor in
// two forms, the planned list is the list the migrated file holds.
func TestRenamedClaudePluginsMatchesTheFile(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ids   []string
		files string
	}{
		{
			"retired bare then successor in the marketplace",
			[]string{"forward-compaction", "handoff-compaction@professor"},
			`["forward-compaction","handoff-compaction@professor"]`,
		},
		{
			"retired in the marketplace then successor bare",
			[]string{"forward-compaction@professor", "handoff-compaction"},
			`["forward-compaction@professor","handoff-compaction"]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(`{"claude":{"plugins":`+tc.files+`}}`), 0o600); err != nil {
				t.Fatal(err)
			}
			content, _, err := PluginRenameMigration(path, testRenames)
			if err != nil {
				t.Fatal(err)
			}
			var file struct {
				Claude struct {
					Plugins []string `json:"plugins"`
				} `json:"claude"`
			}
			if err := json.Unmarshal(content, &file); err != nil {
				t.Fatal(err)
			}
			plugins := make([]ClaudePlugin, 0, len(tc.ids))
			for _, id := range tc.ids {
				plugins = append(plugins, ClaudePlugin{ID: id})
			}
			var planned []string
			for _, plugin := range RenamedClaudePlugins(plugins, testRenames.Names) {
				planned = append(planned, plugin.ID)
			}
			if !slices.Equal(planned, file.Claude.Plugins) || len(planned) != 1 {
				t.Fatalf("planned %v, file holds %v; want one equal entry", planned, file.Claude.Plugins)
			}
		})
	}
}
