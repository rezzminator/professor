package doctor

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// An account env number or boolean is read as the text Claude Code, a JavaScript program, makes of it (a number is a
// float64 there), with or without claude.settings over it.
func TestRemoteControlSettingsEnvText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	must(t, os.WriteFile(path, []byte(`{"env":{"LARGE":12345678901234567890,"MILLION":1000000,`+
		`"FRACTION":1.50,"EXPONENT":1e3,"YES":true,"NO":false,"TEXT":"1e+06","UNSET":null}}`), 0o600))
	for _, test := range []struct {
		name    string
		overlay map[string]any
		want    map[string]string
	}{
		{name: "file alone", want: map[string]string{
			"LARGE": "12345678901234567000", "MILLION": "1000000", "FRACTION": "1.5", "EXPONENT": "1000",
			"YES": "true", "NO": "false", "TEXT": "1e+06",
		}},
		{name: "under claude.settings", overlay: map[string]any{"env": map[string]any{"OTHER": "x"}}, want: map[string]string{
			"LARGE": "12345678901234567000", "MILLION": "1000000", "FRACTION": "1.5", "EXPONENT": "1000",
			"YES": "true", "NO": "false", "TEXT": "1e+06", "OTHER": "x",
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings, err := readEffectiveRemoteControlSettings(path, test.overlay)
			if err != nil {
				t.Fatalf("readEffectiveRemoteControlSettings: %v", err)
			}
			if got := settings.Env; !maps.Equal(got, test.want) {
				t.Errorf("env = %q, want %q", got, test.want)
			}
		})
	}
}
