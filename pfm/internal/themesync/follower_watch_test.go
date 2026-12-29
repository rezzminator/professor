package themesync

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The follower watches what moves the source: each account's real
// settings.json, each distinct real themes dir once, and the macOS global
// preferences; a symlinked account is watched by its real path.
func TestFollowerWatchesRealSettingsThemesDirsAndTheGlobalPreferences(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	for _, rel := range []string{".claude", ".claude2"} {
		noErr(t, os.MkdirAll(filepath.Join(home, rel, "themes"), 0o755))
		noErr(t, os.WriteFile(filepath.Join(home, rel, "settings.json"), []byte("{}"), 0o644))
	}
	noErr(t, os.MkdirAll(filepath.Join(home, ".cc"), 0o755))
	noErr(t, os.Symlink(filepath.Join(home, ".claude2"), filepath.Join(home, ".cc", "2")))
	canonical := func(rel string) string {
		resolved := try(filepath.EvalSymlinks(filepath.Join(home, rel)))(t)
		return resolved
	}
	want := []string{
		canonical(".claude/settings.json"), canonical(".claude/themes"),
		canonical(".claude2/settings.json"), canonical(".claude2/themes"),
		filepath.Join(home, ".config", "herdr", "sessions", "review", "herdr-client.log"),
		filepath.Join(home, "Library", "Preferences", ".GlobalPreferences.plist"),
	}
	got := try(followerWatchPaths(home, true, []string{"review"}))(t)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("watch paths = %v, want %v", got, want)
	}
	plist := try(followerPlist("/opt/pfm", home, "/s", []string{"review"}))(t)
	for _, path := range want {
		if !strings.Contains(plist, "<string>"+path+"</string>") {
			t.Errorf("plist does not watch %s:\n%s", path, plist)
		}
	}
}
