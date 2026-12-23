package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPlanRetiredPluginDisableMovesTheOptions: the retired id's pluginConfigs
// entry reaches the successor with its value whole, the successor's own entry
// winning, through a symlinked settings.json whose file is backed up where the
// message says; a second plan finds nothing to do.
func TestPlanRetiredPluginDisableMovesTheOptions(t *testing.T) {
	const name = "thinking-harder"
	target := &ClaudePluginTarget{Name: name, ID: ownID(name), Own: true}
	retired := []string{"auto-effort@professor", "auto-effort-control@professor"}
	for _, tc := range []struct{ name, before, after string }{
		{
			name:   "moved whole",
			before: `{"pluginConfigs":{"auto-effort@professor":{"options":{"floor":"high","n":12345678901234567}}}}`,
			after:  `{"pluginConfigs":{"thinking-harder@professor":{"options":{"floor":"high","n":12345678901234567}}}}`,
		},
		{
			name: "the successor's entry wins",
			before: `{"pluginConfigs":{"auto-effort-control@professor":{"options":{"floor":"low"}},` +
				`"thinking-harder@professor":{"options":{"floor":"max"}}}}`,
			after: `{"pluginConfigs":{"thinking-harder@professor":{"options":{"floor":"max"}}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file, link := filepath.Join(dir, "store.json"), filepath.Join(dir, "settings.json")
			writeFixture(t, file, tc.before)
			if err := os.Symlink(file, link); err != nil {
				t.Fatal(err)
			}
			backup := filepath.Join(dir, "backups", "settings.json")
			message, edit, err := planRetiredPluginDisable(link, target, retired, backup)
			if err != nil || !strings.Contains(message, " (original kept as "+backup+"): ") {
				t.Fatalf("plan = %q, %v; want an edit", message, err)
			}
			if err := edit(); err != nil {
				t.Fatalf("edit: %v", err)
			}
			want, err := encodeSettingsDocument(decodedSettings(t, tc.after))
			if err != nil {
				t.Fatal(err)
			}
			if got := readFixture(t, file); got != string(want) {
				t.Fatalf("%s = %s, want %s", file, got, want)
			}
			if got := readFixture(t, backup); got != tc.before {
				t.Fatalf("backup = %s, want %s", got, tc.before)
			}
			if again, _, err := planRetiredPluginDisable(link, target, retired, backup); err != nil || again != "" {
				t.Fatalf("second plan = %q, %v; want nothing", again, err)
			}
		})
	}
}

// decodedSettings is body as a settings document, every number exact.
func decodedSettings(t *testing.T, body string) map[string]any {
	t.Helper()
	var document map[string]any
	if err := unmarshalKeepingNumbers([]byte(body), &document); err != nil {
		t.Fatal(err)
	}
	return document
}
