package installer

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// A log folder is held while any live id shares its bare name; unreadable never answers.
func TestPluginNameHeld(t *testing.T) {
	retiredIDs := []string{"tinsel@professor", "tinsel@inline"}
	for _, tc := range []struct {
		name, settings, local, installs, wantErr, wantUnread string
		fifo                                                 bool
		held                                                 bool
	}{
		{
			name:  "another marketplace's id enabled in settings.local.json holds it",
			local: `{"enabledPlugins":{"tinsel@other":true}}`, held: true,
		},
		{
			name: "another marketplace's id installed for one project holds it",
			installs: `{"version":2,"plugins":{"tinsel@other":[{"scope":"project","projectPath":"/work/app",` +
				`"installPath":"/x/cache/other/tinsel/1.0"}]}}`,
			held: true,
		},
		{
			name: "a settings.json that is a FIFO is an error", fifo: true,
			wantErr: "{second}/settings.json blocks the check that no other plugin named tinsel still writes there: " +
				"read {second}/settings.json: not a regular file",
		},
		{
			name:     "another marketplace's id keyed disabled holds it",
			settings: `{"enabledPlugins":{"tinsel@other":false}}`, held: true,
		},
		{
			name:     "another marketplace's id installed holds it",
			installs: `{"version":2,"plugins":{"tinsel@other":[]}}`, held: true,
		},
		{
			name:     "only retired ids hold nothing",
			settings: `{"enabledPlugins":{"tinsel@professor":true}}`,
			installs: `{"version":2,"plugins":{"tinsel@inline":[]}}`,
		},
		{
			name:     "a longer name sharing the prefix holds nothing",
			settings: `{"enabledPlugins":{"tinselly@other":true}}`,
			installs: `{"version":2,"plugins":{"tinsel-x@other":[]}}`,
		},
		{
			name:  "a settings.local.json that does not parse is unread, never an error",
			local: `{"enabledPlugins":`,
			wantUnread: "{second}/settings.local.json blocks the check that no other plugin named tinsel still " +
				"writes there: parse {second}/settings.local.json: unexpected EOF",
		},
		{
			name:  "an unread settings.local.json still lets another record hold it",
			local: `{"enabledPlugins":`, installs: `{"version":2,"plugins":{"tinsel@other":[]}}`, held: true,
		},
		{
			name:     "an unreadable settings file is an error",
			settings: `{"enabledPlugins":`,
			wantErr: "{second}/settings.json blocks the check that no other plugin named tinsel still writes there: " +
				"parse {second}/settings.json: unexpected EOF",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, second := t.TempDir(), t.TempDir()
			if tc.settings != "" {
				writeFixture(t, filepath.Join(second, "settings.json"), tc.settings)
			}
			if tc.local != "" {
				writeFixture(t, filepath.Join(second, "settings.local.json"), tc.local)
			}
			if tc.fifo {
				must(t, syscall.Mkfifo(filepath.Join(second, "settings.json"), 0o600))
			}
			if tc.installs != "" {
				writeFixture(t, filepath.Join(second, "plugins", "installed_plugins.json"), tc.installs)
			}
			type answer struct {
				held   bool
				unread []string
				err    error
			}
			answered := make(chan answer, 1)
			go func() {
				held, unread, err := pluginNameHeld([]string{first, second}, "tinsel", retiredIDs)
				answered <- answer{held, unread, err}
			}()
			got, _ := testwait.Receive(t, "pluginNameHeld answers without blocking on "+second, answered)
			gotErr := ""
			if got.err != nil {
				gotErr = got.err.Error()
			}
			gotUnread := strings.Join(got.unread, "; ")
			wantErr := strings.ReplaceAll(tc.wantErr, "{second}", second)
			wantUnread := strings.ReplaceAll(tc.wantUnread, "{second}", second)
			if got.held != tc.held || gotErr != wantErr || gotUnread != wantUnread {
				t.Fatalf("pluginNameHeld = %t, unread %q, %q; want %t, %q, %q (dir %s)",
					got.held, gotUnread, gotErr, tc.held, wantUnread, wantErr, second)
			}
		})
	}
}
