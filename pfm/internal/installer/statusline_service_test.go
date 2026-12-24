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

// The status-line source daemon across its life, per service manager: install starts it, an unchanged
// reinstall restarts nothing, a changed pfm binary restarts the running one, a restart that could not be
// done or did not come back is retried by the next install, and uninstall removes it.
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
					MCPConfigPath: testConfigPath(t), Sleep: func(time.Duration) {},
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
			kick := []string{"launchctl kickstart -k " + domain + "/" + label}

			step("install", ModeApply, []string{enable}, load)
			if _, err := os.Stat(definition); err != nil {
				t.Fatalf("install left no %s: %v", definition, err)
			}
			runner.statuslineState = "active"
			// The fake answers no path unit state, so systemd enables again, which restarts nothing.
			step("unchanged reinstall", ModeApply, []string{enable}, nil)
			writeFixture(t, binary, "build two, longer")
			step("binary change", ModeApply, []string{enable, reloadUnits, restart}, kick)
			step("unchanged after the change", ModeApply, []string{enable}, nil)

			if !systemd {
				// A print that got no answer says nothing about the daemon: it may run the old build.
				writeFixture(t, binary, "build two and a half")
				runner.statuslinePrintsLost = 2 // the preflight plan asks first, then the install
				step("binary change, state unread", ModeApply, nil, kick)
				step("unchanged after the unread state", ModeApply, nil, nil)

				// A restart that failed records nothing: the next install restarts again.
				writeFixture(t, binary, "build two and three quarters")
				runner.failKickstart = true
				if _, err := run(ModeApply); err == nil ||
					!strings.Contains(err.Error(), "launchctl kickstart -k "+domain+"/"+label) {
					t.Fatalf("install over a failing kickstart = %v", err)
				}
				runner.failKickstart = false
				step("retry after the failed restart", ModeApply, nil, kick)
			}

			if systemd {
				writeFixture(t, binary, "build three, longer still")
				runner.manager = false
				step("manager unreachable", ModeApply, nil, nil)
				runner.manager = true
				step("manager back", ModeApply, []string{enable, reloadUnits, restart}, nil)

				writeFixture(t, binary, "build four")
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

			stamp := filepath.Join(managedRootForHome(home), "statusline-service.sha256")
			recorded, err := os.ReadFile(stamp)
			if err != nil {
				t.Fatal(err)
			}
			_, binaryDigest, _ := strings.Cut(string(recorded), " ")
			writeFixture(t, stamp, "older "+binaryDigest)
			step("a definition written but never loaded", ModeApply, []string{enable, reloadUnits, restart}, load)

			units := "pfm-name-sync.path pfm-name-sync.timer pfm-schedule.timer " + unit
			// A record that cannot be removed is reported once the service is gone.
			if err := os.Remove(stamp); err != nil {
				t.Fatal(err)
			}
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
			if err := os.Remove(filepath.Join(stamp, "held")); err != nil {
				t.Fatal(err)
			}
			step("uninstall again", ModeUninstall, nil, nil)
			if _, err := os.Lstat(definition); !os.IsNotExist(err) {
				t.Fatalf("uninstall left %s: %v", definition, err)
			}
			if _, err := os.Lstat(stamp); !os.IsNotExist(err) {
				t.Fatalf("uninstall left %s: %v", stamp, err)
			}
		})
	}
}
