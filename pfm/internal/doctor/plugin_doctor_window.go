package doctor

import (
	"os"
	"path/filepath"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudeplugin"
)

// pluginDoctorWindow is how far back a plugin doctor looks for logged faults
// when its plugin was installed or updated earlier.
const pluginDoctorWindow = 24 * time.Hour

// pluginCopiedAt is when pfm last wrote the directory-marketplace copy at
// folder, the modification time of its .claude-plugin/plugin.json, which every
// copy refresh writes anew and Claude Code never rewrites; zero for no folder.
// A manifest that cannot be read is zero too: the window then falls back to
// the install entry, and the doctor's own run reports the broken copy.
func pluginCopiedAt(folder string) time.Time {
	if folder == "" {
		return time.Time{}
	}
	info, err := os.Stat(filepath.Join(folder, ".claude-plugin", "plugin.json"))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// pluginDoctorSince is the later of now − pluginDoctorWindow, the install's
// lastUpdated (else, absent or unreadable, installedAt) and copiedAt, the copy
// refresh a same-version update makes without touching the install entry,
// rounded up to the whole second, RFC 3339 in UTC: a fault an older build of
// the plugin logged never reddens its doctor.
func pluginDoctorSince(now time.Time, install claudeplugin.Install, copiedAt time.Time) string {
	since := now.Add(-pluginDoctorWindow)
	if copiedAt.After(since) {
		since = copiedAt
	}
	for _, stamp := range []string{install.LastUpdated, install.InstalledAt} {
		if updated, err := time.Parse(time.RFC3339, stamp); err == nil {
			if updated.After(since) {
				since = updated
			}
			break
		}
	}
	if whole := since.Truncate(time.Second); !whole.Equal(since) {
		since = whole.Add(time.Second)
	}
	return since.UTC().Format(time.RFC3339)
}
