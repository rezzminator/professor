package paths

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The session's model-switch.json is looked up under every project folder of
// forward-compaction's state, the session id through the plugin's `segment`
// (src/disk.ts), the most recently modified file winning.
func TestForwardCompactionModelSwitchFile(t *testing.T) {
	type file struct {
		project, session string
		age              time.Duration
	}
	for _, test := range []struct {
		name, homeName, session string
		files                   []file
		noRoot                  bool
		want                    string // relative to the state root; "" is no file
	}{
		{name: "under one project folder", session: "s1", files: []file{{"professor", "s1", time.Minute}}, want: "professor/s1/model-switch.json"},
		{name: "under two, the newer wins", session: "s1", files: []file{{"old", "s1", time.Hour}, {"new", "s1", time.Minute}}, want: "new/s1/model-switch.json"},
		{name: "another session's file", session: "s1", files: []file{{"professor", "s2", time.Minute}}},
		{name: "root absent", session: "s1", noRoot: true},
		{name: "home path holds a bracket", homeName: "h[1", session: "s1", files: []file{{"acme", "s1", time.Minute}}, want: "acme/s1/model-switch.json"},
		{name: "session id rewritten", session: "a/b c:é😀.x_-Z", files: []file{{"acme", "a-b-c-.x_-Z", time.Minute}}, want: "acme/a-b-c-.x_-Z/model-switch.json"},
		{name: "leading dots of the session dropped", session: "..s", files: []file{{"acme", "s", time.Minute}}, want: "acme/s/model-switch.json"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), test.homeName)
			root := filepath.Join(home, ".local", "state", "forward-compaction")
			if !test.noRoot {
				if err := os.MkdirAll(root, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range test.files {
				path := filepath.Join(root, f.project, f.session, "model-switch.json")
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
				stamp := time.Now().Add(-f.age)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
			}
			want := ""
			if test.want != "" {
				want = filepath.Join(root, filepath.FromSlash(test.want))
			}
			if got, err := ForwardCompactionModelSwitchFile(home, test.session); err != nil || got != want {
				t.Errorf("= %q, %v; want %q and no error", got, err, want)
			}
		})
	}
	for _, test := range []struct{ home, session, wantErr string }{
		{"/h", "", "forward-compaction model switch file: empty session id"},
		{"", "s", "forward-compaction model switch file: the home directory is unknown"},
	} {
		got, err := ForwardCompactionModelSwitchFile(test.home, test.session)
		if err == nil || err.Error() != test.wantErr {
			t.Errorf("home %q session %q: = %q, %v; want error %q", test.home, test.session, got, err, test.wantErr)
		}
	}
}
