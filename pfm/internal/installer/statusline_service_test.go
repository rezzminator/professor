package installer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// The status-line source daemon across its life, per service manager: install starts it, a reinstall and a
// changed pfm binary restart nothing (the daemon goes on as the new build by itself), a changed definition
// restarts it, a restart that could not be done or did not come back is retried by the next install, and
// uninstall removes it.
func TestStatuslineServiceLifecycle(t *testing.T) {
	t.Parallel()
	const (
		unit    = "pfm-statusline.service"
		label   = "com.professor.pfm.statusline"
		enable  = "systemctl --user enable --now " + unit
		restart = "systemctl --user restart " + unit
		// A restart reads the unit file again first: the install that wrote it may have had no manager to ask.
		reloadUnits = "systemctl --user daemon-reload"
	)
	domain := "gui/" + strconv.Itoa(os.Getuid())
	for _, kind := range schedulerKinds {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			binary := filepath.Join(home, ".local", "bin", "pfm")
			writeFixture(t, binary, "build one")
			systemd := kind == servicemanager.KindSystemd
			definition := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
			if systemd {
				definition = filepath.Join(home, ".config", "systemd", "user", unit)
			}
			runner := &fakeRunner{manager: true, statuslineState: "inactive"}
			// run installs or uninstalls and returns what it asked the manager to do to the daemon.
			run := func(mode Mode) ([]string, error) {
				runner.calls = nil
				_, err := Run(context.Background(), Options{
					ConfigPath: testConfigPath(t), Sleep: func(time.Duration) {},
					Mode: mode, Home: home, Runner: runner, scheduler: schedulerFor(kind),
				})
				var calls []string
				for index, call := range runner.calls {
					if call == restart && runner.calls[index-1] == reloadUnits {
						calls = append(calls, reloadUnits)
					}
					if strings.Contains(call, "statusline") && !strings.Contains(call, " show ") &&
						!strings.Contains(call, " print ") {
						calls = append(calls, call)
					}
				}
				return calls, err
			}
			step := func(name string, mode Mode, systemdWant, launchdWant []string) {
				t.Helper()
				want := launchdWant
				if systemd {
					want = systemdWant
				}
				calls, err := run(mode)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if !slices.Equal(calls, want) {
					t.Fatalf("%s calls = %q, want %q", name, calls, want)
				}
			}
			// The fake launchctl answers every label as loaded, so a written plist is booted out first.
			load := []string{
				"launchctl bootout " + domain + "/" + label,
				"launchctl bootstrap " + domain + " " + definition,
			}

			step("install", ModeApply, []string{enable}, load)
			if _, err := os.Stat(definition); err != nil {
				t.Fatalf("install left no %s: %v", definition, err)
			}
			runner.statuslineState = "active"
			// The fake answers no path unit state, so systemd enables again, which restarts nothing.
			step("unchanged reinstall", ModeApply, []string{enable}, nil)
			writeFixture(t, binary, "build two, longer")
			step("binary change", ModeApply, []string{enable}, nil)

			// The definition comes with the build, so a record of another one stands in for its change.
			stamp := filepath.Join(managedRootForHome(home), "statusline-service.sha256")
			recorded, err := os.ReadFile(stamp)
			must(t, err)
			writeFixture(t, stamp, string(recorded)+" the binary an earlier install recorded")
			step("an earlier install's record", ModeApply, []string{enable}, nil)

			if systemd {
				writeFixture(t, stamp, "older")
				runner.manager = false
				step("manager unreachable", ModeApply, nil, nil)
				runner.manager = true
				step("manager back", ModeApply, []string{enable, reloadUnits, restart}, nil)

				writeFixture(t, stamp, "older")
				runner.statuslineState = "activating"
				_, err := run(ModeApply)
				want := "fleet unit pfm-statusline.service is activating 3s after start — " +
					"journalctl --user -u pfm-statusline.service -n 20"
				if err == nil || err.Error() != want {
					t.Fatalf("restart that did not come back = %v, want %q", err, want)
				}
				runner.statuslineState = "active"
				step("retry", ModeApply, []string{enable, reloadUnits, restart}, nil)
			}

			writeFixture(t, stamp, "older")
			step("a definition written but never loaded", ModeApply, []string{enable, reloadUnits, restart}, load)
			step("unchanged after the load", ModeApply, []string{enable}, nil)

			units := "pfm-name-sync.path pfm-name-sync.timer pfm-schedule.timer " + unit
			// A record that cannot be removed is reported once the service is gone.
			must(t, os.Remove(stamp))
			writeFixture(t, filepath.Join(stamp, "held"), "")
			calls, err := run(ModeUninstall)
			want := []string{"launchctl bootout " + domain + "/" + label}
			if systemd {
				want = []string{"systemctl --user stop " + units, "systemctl --user disable " + units}
			}
			if !slices.Equal(calls, want) {
				t.Fatalf("uninstall over a stuck record calls = %q, want %q (%v)", calls, want, err)
			}
			if stuck := "remove " + stamp + ": directory not empty"; err == nil || err.Error() != stuck {
				t.Fatalf("uninstall over a stuck record = %v, want %q", err, stuck)
			}
			must(t, os.Remove(filepath.Join(stamp, "held")))
			step("uninstall again", ModeUninstall, nil, nil)
			wantGone(t, definition)
			wantGone(t, stamp)
		})
	}
}
