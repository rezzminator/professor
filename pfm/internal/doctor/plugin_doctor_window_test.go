package doctor

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// The window starts at the latest of 24 hours ago, the install entry's stamp
// and the copy's refresh, rounded up to the whole second; each bound wins only
// when it is the latest.
func TestPluginDoctorSince(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	updated := claudeplugin.Install{LastUpdated: "2026-12-01T04:47:01.154Z"}
	for _, scenario := range []struct {
		name     string
		install  claudeplugin.Install
		copiedAt time.Time
		want     string
	}{
		{name: "no stamp and no copy", want: "2026-11-30T12:00:00Z"},
		{name: "copy older than the window", copiedAt: now.Add(-25 * time.Hour), want: "2026-11-30T12:00:00Z"},
		{name: "install entry latest", install: updated, copiedAt: now.Add(-8 * time.Hour), want: "2026-12-01T04:47:02Z"},
		{
			name: "copy refresh latest", install: updated,
			copiedAt: time.Date(2026, 12, 1, 6, 0, 0, 1, time.UTC), want: "2026-12-01T06:00:01Z",
		},
		{
			name: "copy refresh on a whole second", install: updated,
			copiedAt: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC), want: "2026-12-01T06:00:00Z",
		},
	} {
		if got := pluginDoctorSince(now, scenario.install, scenario.copiedAt); got != scenario.want {
			t.Errorf("%s: since = %s, want %s", scenario.name, got, scenario.want)
		}
	}
}

// The copy's refresh is its manifest's modification time; no folder, or a
// folder without a manifest, is no refresh.
func TestPluginCopiedAt(t *testing.T) {
	folder := t.TempDir()
	if got := pluginCopiedAt(folder); !got.IsZero() {
		t.Fatalf("no manifest in %s: copiedAt = %s, want zero", folder, got)
	}
	manifest := filepath.Join(folder, ".claude-plugin", "plugin.json")
	writeTestFile(t, manifest, `{"name":"x"}`)
	stamp := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	if err := os.Chtimes(manifest, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if got := pluginCopiedAt(folder); !got.Equal(stamp) {
		t.Fatalf("manifest %s: copiedAt = %s, want %s", manifest, got, stamp)
	}
	if got := pluginCopiedAt(""); !got.IsZero() {
		t.Fatalf("no folder: copiedAt = %s, want zero", got)
	}
}
