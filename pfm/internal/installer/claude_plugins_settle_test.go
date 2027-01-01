package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The retired entry's options move whole unless the successor already set an option.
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
			must(t, os.Symlink(file, link))
			backup := filepath.Join(dir, "backups", "settings.json")
			message, edit, err := planRetiredPluginDisable(link, target, retired, backup)
			if err != nil || !strings.Contains(message, " (original kept as "+backup+"): ") {
				t.Fatalf("plan = %q, %v; want an edit", message, err)
			}
			must(t, edit())
			want, err := encodeSettingsDocument(decodedSettings(t, tc.after))
			must(t, err)
			wantContent(t, file, string(want))
			wantContent(t, backup, tc.before)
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
	must(t, unmarshalKeepingNumbers([]byte(body), &document))
	return document
}
