package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An unwritable reload signal warns; the install and the refreshed copies stay.
func TestSignalPluginReloadFailedWriteWarns(t *testing.T) {
	home := t.TempDir()
	// A file where the state folder belongs: no folder can be made under it.
	writeFixture(t, filepath.Join(home, ".local"), "not a folder")
	out := &bytes.Buffer{}
	inst := &engine{options: Options{
		Home:   home,
		Stdout: out,
		Now:    func() time.Time { return time.UnixMilli(1766332800123) },
	}, apply: true}
	inst.signalPluginReload([]string{"alpha"})
	signal := filepath.Join(home, ".local", "state", "professor", "reload.json")
	want := "  change  signal open chats to reload plugins (alpha refreshed): write " + signal + "\n" +
		"  warn    open chats keep their old plugin code until each runs /reload-plugins\n"
	if got := out.String(); got != want {
		t.Fatalf("output\n got %q\nwant %q", got, want)
	}
	if _, err := os.Stat(signal); err == nil {
		t.Fatalf("reload signal %s written under a file", signal)
	}
}
