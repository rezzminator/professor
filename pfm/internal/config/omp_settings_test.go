package config

import (
	"encoding/json"
	"testing"
)

// TestOMPSettingsLoadSummaryAndMarshal holds the decoded omp.settings, its
// `pfm config show` line and what a load of Marshal's bytes reads back.
func TestOMPSettingsLoadSummaryAndMarshal(t *testing.T) {
	home := t.TempDir()
	for _, tc := range []struct {
		name, json, summary string
		want                map[string]any
	}{
		{"unset", `{"version":2}`, "config omp.settings=none (default)\n", nil},
		{"null", `{"version":2,"omp":{"settings":null}}`, "config omp.settings=none (default)\n", nil},
		{"empty", `{"version":2,"omp":{"settings":{}}}`, "config omp.settings={} (file)\n", map[string]any{}},
		{
			"every shape", `{"version":2,"omp":{"settings":{"tui.screen":null,"task.maxConcurrency":8,"a":{"b":["c"]}}}}`,
			`config omp.settings={"a":{"b":["c"]},"task.maxConcurrency":8,"tui.screen":null} (file)` + "\n",
			map[string]any{
				"tui.screen": nil, "task.maxConcurrency": json.Number("8"), "a": map[string]any{"b": []any{"c"}},
			},
		},
	} {
		loaded := loadBody(t, home, tc.json)
		wantEqual(t, tc.name+" omp.settings", loaded.OMP.Settings, tc.want)
		wantEqual(t, tc.name+" OMPSettingsSummary", loaded.OMPSettingsSummary(), tc.summary)
		encoded, err := Marshal(loaded, false)
		must(t, err)
		wantEqual(t, tc.name+" after a round trip", loadBody(t, home, string(encoded)).OMP.Settings, tc.want)
	}
	path := writeConfig(t, `{"version":2,"omp":{"settings":["tui.screen"]}}`)
	want := "config " + path + ": omp.settings must be an object of omp setting keys"
	if _, err := Load(path, home, nil); errText(err) != want {
		t.Errorf("a list for omp.settings: %v, want %q", err, want)
	}
}
