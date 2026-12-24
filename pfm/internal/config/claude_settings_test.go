package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// An account's claude.settings lays over the machine's: a leaf it sets wins, env merges variable by
// variable, any other key is replaced whole; an account without one gets the machine's; pfm config's
// write-back keeps each layer where the file put it.
func TestEffectiveClaudeLaysTheAccountsSettingsOverTheMachines(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	content := `{"claude":{"settings":{"theme":"dark","env":{"KEEP":"machine","MODEL":"machine"},` +
		`"permissions":{"allow":["Read"]}}},"accounts":[` +
		`{"id":1,"configDir":"~/one","claude":{"settings":{"apiKeyHelper":"/opt/key-helper",` +
		`"env":{"MODEL":"account","ANTHROPIC_BASE_URL":"https://gateway.example.test"},"permissions":{"deny":["Bash"]}}}},` +
		`{"id":2,"configDir":"~/two"},{"id":3,"configDir":"~/three","claude":{"permissionMode":"auto"}}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	machine := map[string]any{
		"theme": "dark", "env": map[string]any{"KEEP": "machine", "MODEL": "machine"},
		"permissions": map[string]any{"allow": []any{"Read"}},
	}
	overlay := map[string]any{
		"apiKeyHelper": "/opt/key-helper", "permissions": map[string]any{"deny": []any{"Bash"}},
		"env": map[string]any{"MODEL": "account", "ANTHROPIC_BASE_URL": "https://gateway.example.test"},
	}
	merged := map[string]any{
		"theme": "dark", "apiKeyHelper": "/opt/key-helper", "permissions": map[string]any{"deny": []any{"Bash"}},
		"env": map[string]any{
			"KEEP": "machine", "MODEL": "account", "ANTHROPIC_BASE_URL": "https://gateway.example.test",
		},
	}
	loaded, err := Load(path, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		for _, row := range []struct {
			id               int
			effective, layer map[string]any
		}{{1, merged, overlay}, {2, machine, nil}, {3, machine, nil}, {9, machine, nil}} {
			if got := loaded.EffectiveClaude(row.id).Settings; !reflect.DeepEqual(got, row.effective) {
				t.Errorf("round %d: EffectiveClaude(%d).Settings = %#v, want %#v (%s)",
					round, row.id, got, row.effective, path)
			}
			if got := loaded.AccountClaudeSettings(row.id); !reflect.DeepEqual(got, row.layer) {
				t.Errorf("round %d: AccountClaudeSettings(%d) = %#v, want %#v (%s)",
					round, row.id, got, row.layer, path)
			}
		}
		if !reflect.DeepEqual(loaded.Claude.Settings, machine) {
			t.Fatalf("round %d: machine claude.settings = %#v, want %#v untouched (%s)",
				round, loaded.Claude.Settings, machine, path)
		}
		encoded, err := Marshal(loaded, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			t.Fatal(err)
		}
		if loaded, err = Load(path, t.TempDir(), nil); err != nil {
			t.Fatalf("reload of the written file %s: %v", path, err)
		}
	}
}
