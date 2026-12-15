package config

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

var testRenames = PluginRenames{
	Names:       map[string]string{"forward-compaction": "handoff-compaction"},
	EnvPrefixes: map[string]string{"FORWARD_COMPACTION_": "HANDOFF_COMPACTION_"},
}

// TestPluginRenameMigration: each retired plugin name and variable in the
// machine file takes its successor's, the successor winning where both are
// set; a file naming none is left alone; an unparsable file is an error.
func TestPluginRenameMigration(t *testing.T) {
	for _, tc := range []struct {
		name, file, wantErr string
		want                map[string]any
		changes             []string
	}{
		{
			name: "bare name, object entry, both env maps",
			file: `{"version":2,"claude":{"plugins":["auto-effort",{"id":"forward-compaction@professor","source":"o/r"}],` +
				`"env":{"FORWARD_COMPACTION_DEBUG":"1","OTHER":"x"},"settings":{"cleanupPeriodDays":5,"env":{"FORWARD_COMPACTION_MAIN_FORK":"1"}}}}`,
			want: map[string]any{"version": 2.0, "claude": map[string]any{
				"plugins":  []any{"auto-effort", map[string]any{"id": "handoff-compaction@professor", "source": "o/r"}},
				"env":      map[string]any{"HANDOFF_COMPACTION_DEBUG": "1", "OTHER": "x"},
				"settings": map[string]any{"cleanupPeriodDays": 5.0, "env": map[string]any{"HANDOFF_COMPACTION_MAIN_FORK": "1"}},
			}},
			changes: []string{
				"claude.plugins: forward-compaction@professor → handoff-compaction@professor",
				"claude.env: FORWARD_COMPACTION_DEBUG → HANDOFF_COMPACTION_DEBUG",
				"claude.settings.env: FORWARD_COMPACTION_MAIN_FORK → HANDOFF_COMPACTION_MAIN_FORK",
			},
		},
		{
			name: "successor already listed and set: the old ones go",
			file: `{"claude":{"plugins":["forward-compaction","handoff-compaction"],` +
				`"env":{"FORWARD_COMPACTION_DEBUG":"1","HANDOFF_COMPACTION_DEBUG":"0"}}}`,
			want: map[string]any{"claude": map[string]any{
				"plugins": []any{"handoff-compaction"}, "env": map[string]any{"HANDOFF_COMPACTION_DEBUG": "0"},
			}},
			changes: []string{
				"claude.plugins: forward-compaction dropped (handoff-compaction is listed)",
				"claude.env: FORWARD_COMPACTION_DEBUG dropped (HANDOFF_COMPACTION_DEBUG is set)",
			},
		},
		{
			name: "successor listed as an id: the bare old one goes",
			file: `{"claude":{"plugins":["forward-compaction","handoff-compaction@professor"]}}`,
			want: map[string]any{"claude": map[string]any{"plugins": []any{"handoff-compaction@professor"}}},
			changes: []string{
				"claude.plugins: forward-compaction dropped (handoff-compaction is listed)",
			},
		},
		{
			name: "successor listed bare: the old id goes",
			file: `{"claude":{"plugins":["forward-compaction@professor","handoff-compaction"]}}`,
			want: map[string]any{"claude": map[string]any{"plugins": []any{"handoff-compaction"}}},
			changes: []string{
				"claude.plugins: forward-compaction@professor dropped (handoff-compaction@professor is listed)",
			},
		},
		{name: "nothing retired", file: `{"claude":{"plugins":["handoff-compaction"],"env":{"FORWARD_COMPACTIONX":"1"}}}`},
		{name: "no claude section", file: `{"version":2}`},
		{name: "unparsable", file: `{"claude":`, wantErr: "x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			content, changes, err := PluginRenameMigration(path, testRenames)
			if (err != nil) != (tc.wantErr != "") {
				t.Fatalf("err = %v, want error %t", err, tc.wantErr != "")
			}
			if !slices.Equal(changes, tc.changes) {
				t.Fatalf("changes = %q, want %q", changes, tc.changes)
			}
			if tc.want == nil {
				if content != nil {
					t.Fatalf("content = %s, want nil", content)
				}
				return
			}
			var got map[string]any
			if err := json.Unmarshal(content, &got); err != nil {
				t.Fatalf("content %s: %v", content, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("content = %v, want %v", got, tc.want)
			}
			var loaded struct {
				Claude struct {
					Plugins []json.RawMessage `json:"plugins"`
				} `json:"claude"`
			}
			if err := json.Unmarshal(content, &loaded); err != nil {
				t.Fatal(err)
			}
			if _, err := decodeClaudePlugins(loaded.Claude.Plugins); err != nil {
				t.Fatalf("rewritten list %s does not load: %v", content, err)
			}
		})
	}
	if _, _, err := PluginRenameMigration(
		filepath.Join(t.TempDir(), "absent.json"),
		testRenames,
	); !errors.Is(
		err,
		fs.ErrNotExist,
	) {
		t.Fatalf("absent file err = %v, want fs.ErrNotExist", err)
	}
}

// TestRenamedClaudePlugins: the planned list renames as the file does, the
// successor listed once.
func TestRenamedClaudePlugins(t *testing.T) {
	got := RenamedClaudePlugins([]ClaudePlugin{
		{ID: "forward-compaction"}, {ID: "flights"}, {ID: "handoff-compaction"}, {ID: "forward-compaction@other"},
	}, testRenames.Names)
	want := []ClaudePlugin{{ID: "handoff-compaction"}, {ID: "flights"}, {ID: "handoff-compaction@other"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RenamedClaudePlugins = %v, want %v", got, want)
	}
}
