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
	content := `{"claude":{"settings":{"theme":"dark","outputStyle":"machine",` +
		`"env":{"KEEP":"machine","MODEL":"machine","OFF":"machine"},"permissions":{"allow":["Read"]},` +
		`"hooks":{"Stop":[{"hooks":[{"type":"command","command":"machine"}]}]}}},"accounts":[` +
		`{"id":1,"configDir":"~/one","claude":{"settings":{"apiKeyHelper":"/opt/key-helper",` +
		`"outputStyle":"account","env":{"MODEL":"account","OFF":null,"ANTHROPIC_BASE_URL":"https://gateway.example.test"},` +
		`"permissions":{"deny":["Bash"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"account"}]}]}}}},` +
		`{"id":2,"configDir":"~/two"},{"id":3,"configDir":"~/three","claude":{"permissionMode":"auto"}}]}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	stop := func(commands ...string) map[string]any {
		var groups []any
		for _, command := range commands {
			hook := map[string]any{"type": "command", "command": command}
			groups = append(groups, map[string]any{"hooks": []any{hook}})
		}
		return map[string]any{"Stop": groups}
	}
	machine := map[string]any{
		"theme": "dark", "outputStyle": "machine", "hooks": stop("machine"),
		"env":         map[string]any{"KEEP": "machine", "MODEL": "machine", "OFF": "machine"},
		"permissions": map[string]any{"allow": []any{"Read"}},
	}
	overlay := map[string]any{
		"apiKeyHelper": "/opt/key-helper", "permissions": map[string]any{"deny": []any{"Bash"}},
		"outputStyle": "account", "hooks": stop("account"),
		"env": map[string]any{"MODEL": "account", "OFF": nil, "ANTHROPIC_BASE_URL": "https://gateway.example.test"},
	}
	merged := map[string]any{
		"theme": "dark", "apiKeyHelper": "/opt/key-helper", "permissions": map[string]any{"deny": []any{"Bash"}},
		"outputStyle": "account", "hooks": stop("machine", "account"),
		"env": map[string]any{
			"KEEP": "machine", "MODEL": "account", "OFF": nil, "ANTHROPIC_BASE_URL": "https://gateway.example.test",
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
	names := []string{"ANTHROPIC_BASE_URL", "MODEL", "OFF"}
	for id, want := range map[int][]string{0: names, 1: nil, 2: names} {
		if got := loaded.ForeignAccountEnv(id); !reflect.DeepEqual(got, want) {
			t.Errorf("ForeignAccountEnv(%d) = %q, want %q", id, got, want)
		}
	}
	for _, row := range []struct {
		dir     string
		id      int
		overlay map[string]any
	}{
		{loaded.Accounts[0].ConfigDir, 1, overlay},
		{loaded.Accounts[1].ConfigDir, 2, nil},
		{filepath.Join(t.TempDir(), "elsewhere"), 1, nil},
	} {
		seat, id := loaded.QuerySeat(row.dir, "claude-under-test")
		account, ok := seat.AccountByID(id)
		if id != row.id || !ok || account.ConfigDir != row.dir || seat.Claude.Binary != "claude-under-test" ||
			seat.Claude.Settings != nil || !reflect.DeepEqual(seat.AccountClaudeSettings(id), row.overlay) {
			t.Errorf("QuerySeat(%q) = %#v, %d; want account %d with overlay %#v alone",
				row.dir, seat, id, row.id, row.overlay)
		}
	}
}

func TestDecodeClaudeSettingsChecksSkillOverrides(t *testing.T) {
	for _, row := range []struct{ body, err string }{
		{`{"skillOverrides":null}`, ""},
		{`{"skillOverrides":{"a":"off","b":null}}`, ""},
		{`{"skillOverrides":"off"}`, `claude.settings: "skillOverrides" is not a JSON object`},
		{`{"skillOverrides":{"a":1}}`, `claude.settings: skillOverrides.a is not a string or null`},
	} {
		_, err := DecodeClaudeSettings([]byte(row.body), "claude.settings")
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != row.err {
			t.Errorf("DecodeClaudeSettings(%s) error = %q, want %q", row.body, got, row.err)
		}
	}
}
