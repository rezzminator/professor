package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHomeDirRelativeAndExpanded(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "proj", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	values := Values{Home: home}
	for _, row := range []struct{ dir, want string }{
		{filepath.Join(home, "proj", "x"), "~/proj/x"},
		{home, ""},
		{filepath.Dir(home), ""},
		{home + "-other", ""},
	} {
		if got := values.HomeRelative(row.dir); got != row.want {
			t.Errorf("HomeRelative(%q) = %q; want %q", row.dir, got, row.want)
		}
	}
	for _, row := range []struct{ requested, want string }{
		{"~/proj/x", filepath.Join(home, "proj", "x")},
		{"~/absent/x", home},
		{"/srv/x", "/srv/x"},
	} {
		if got := values.ExpandHomeDir(row.requested); got != row.want {
			t.Errorf("ExpandHomeDir(%q) = %q; want %q", row.requested, got, row.want)
		}
	}
}
