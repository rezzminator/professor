package claudelaunch

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestRenderThemeSyncOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, state        string
		synced, unreadable bool
		// session is the launching process's HERDR_SESSION; sessionPin the theme it pins.
		session, sessionPin string
	}{
		{name: "missing"},
		{name: "disabled", state: `{"enabled":false}`},
		{name: "enabled", state: `{"enabled":true}`, synced: true},
		{name: "malformed", state: `{`, unreadable: true},
		{name: "unreadable", unreadable: true},
		{
			name: "session theme", session: "review", sessionPin: "custom:prism",
			state: `{"enabled":true,"herdrSessions":{"review":{"value":"custom:prism"}}}`,
		},
		{
			name: "session without its own theme", session: "notes", synced: true,
			state: `{"enabled":true,"herdrSessions":{"review":{"value":"custom:prism"}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HERDR_SESSION", tc.session)
			home, machine := renderMachine(t)
			t.Setenv(paths.EnvHome, home)
			installHome := t.TempDir()
			installFakePFM(t, installHome)
			statePath := filepath.Join(home, ".local", "state", "pfm", "theme", "state.json")
			if tc.name != "missing" {
				if err := os.MkdirAll(filepath.Dir(statePath), 0o700); err != nil {
					t.Fatal(err)
				}
				if tc.name == "unreadable" {
					// A directory fails ReadFile even when the fence runs as root.
					if err := os.Mkdir(statePath, 0o700); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(statePath, []byte(tc.state), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			machine.Claude.Theme = "dark"
			machine.Accounts[1].Claude = &pfmconfig.ClaudePrefs{Theme: "custom:launch-pin"}
			_, recorder := obs.Test(t)
			check := func(settings map[string]any) {
				t.Helper()
				value, carried := settings["theme"]
				want := cmp.Or(tc.sessionPin, "custom:launch-pin")
				if carried == tc.synced || (carried && value != want) {
					t.Errorf("theme=%v carried=%t, want carried=%t (%s)", value, carried, !tc.synced, want)
				}
			}
			for _, purpose := range []Purpose{PurposeInteractive, PurposeResume, PurposeLauncher, PurposeQuery} {
				_, parsed := renderParsed(t, Request{Purpose: purpose, Home: installHome, Account: 2}, machine)
				check(parsed.Settings)
			}
			payload, err := RenderHeadless(map[string]any{"theme": "custom:launch-pin"})
			if err != nil {
				t.Fatal(err)
			}
			var settings map[string]any
			if err := json.Unmarshal([]byte(payload), &settings); err != nil {
				t.Fatal(err)
			}
			check(settings)
			found := false
			for _, row := range Resolve(machine, 2) {
				if row.Knob.Name != "theme" {
					continue
				}
				found = true
				if tc.synced && (row.Value != "unset" || row.Won != "theme sync owns it") {
					t.Errorf("sync-owned theme row=%#v", row)
				}
				if want := cmp.Or(tc.sessionPin, "custom:launch-pin"); !tc.synced && row.Value != want {
					t.Errorf("pinned theme row=%#v, want value %s", row, want)
				}
				if want := " (Herdr session review's own theme)"; tc.sessionPin != "" &&
					!strings.HasSuffix(row.Won, want) {
					t.Errorf("session theme row=%#v, want Won ending %q", row, want)
				}
				if tc.unreadable && !strings.Contains(row.Won, "theme sync state unreadable") {
					t.Errorf("unreadable state not reported in theme row=%#v", row)
				}
			}
			if !found {
				t.Error("config output is missing the theme row")
			}
			if tc.unreadable && (!strings.Contains(recorder.Raw(), statePath) ||
				!strings.Contains(recorder.Raw(), "keeping configured theme")) {
				t.Errorf("state failure not logged with fallback and path: %s", recorder.Raw())
			}
		})
	}
}
