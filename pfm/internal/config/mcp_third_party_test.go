package config

import (
	"encoding/json"
	"testing"
)

func TestValidateThirdParty(t *testing.T) {
	const path = "fixture.config.json"
	objectError := "config " + path + ": mcp.thirdParty.x must be a JSON object (a Claude mcpServers entry)"
	for _, tc := range []struct {
		name    string
		entries map[string]json.RawMessage
		want    string
	}{
		{"none", nil, ""},
		{"empty", map[string]json.RawMessage{}, ""},
		{"objects", map[string]json.RawMessage{"x": json.RawMessage(` {"type":"stdio","command":"x"} `), "http": json.RawMessage(`{"type":"http","url":"https://example.invalid/mcp"}`), "empty": json.RawMessage(`{}`)}, ""},
		{"foreign professor", map[string]json.RawMessage{"professor": json.RawMessage(`{}`)}, ""},
		{"string", map[string]json.RawMessage{"x": json.RawMessage(`"y"`)}, objectError},
		{"array", map[string]json.RawMessage{"x": json.RawMessage(`[]`)}, objectError},
		{"null", map[string]json.RawMessage{"x": json.RawMessage(`null`)}, objectError},
		{"number", map[string]json.RawMessage{"x": json.RawMessage(`1`)}, objectError},
		{"boolean", map[string]json.RawMessage{"x": json.RawMessage(`true`)}, objectError},
		{"missing", map[string]json.RawMessage{"x": nil}, objectError},
		{"malformed", map[string]json.RawMessage{"x": json.RawMessage(`{`)}, objectError},
		{"sorted before professor", map[string]json.RawMessage{"professor": json.RawMessage(`{}`), "a": json.RawMessage(`null`)}, "config " + path + ": mcp.thirdParty.a must be a JSON object (a Claude mcpServers entry)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateThirdParty(path, tc.entries)
			if tc.want == "" {
				must(t, err)
			} else if err == nil || err.Error() != tc.want {
				t.Fatalf("validateThirdParty error = %v, want %q", err, tc.want)
			}
		})
	}
}
