package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

func TestUnitStateRunningReadsEveryState(t *testing.T) {
	for state, want := range map[string][2]bool{
		"active": {true, true}, "activating": {true, true}, "deactivating": {true, true},
		"reloading": {true, true}, "refreshing": {true, true},
		"inactive": {false, true}, "failed": {false, true}, "": {false, false}, "maintenance": {false, false},
	} {
		running, known := unitStateRunning(state)
		if running != want[0] || known != want[1] {
			t.Fatalf("unitStateRunning(%q) = (%v, %v), want %v", state, running, known, want)
		}
	}
}

func TestVerifyFleetUnitsActiveNamesUnreadableState(t *testing.T) {
	err := verifyFleetUnitsActive(
		context.Background(),
		stateRunner{err: errors.New("unreadable state")},
		[]string{statuslineUnitName},
	)
	want := "fleet unit pfm-statusline.service state unreadable after start:" +
		" systemctl --user show --property=ActiveState --value pfm-statusline.service: unreadable state"
	if err == nil || err.Error() != want {
		t.Fatalf("verify error = %v, want %q", err, want)
	}
}

func TestInstallReportsAServiceRestartThatDoesNotComeBack(t *testing.T) {
	t.Parallel()
	want := "fleet unit pfm-statusline.service is failed 3s after start — journalctl --user -u pfm-statusline.service -n 20"
	for _, laterFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("later step fails=%v", laterFails), func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			runner := &fakeRunner{manager: true, statuslineState: "active", restartedState: "failed"}
			var output bytes.Buffer
			settled := time.Duration(0)
			_, err := Run(context.Background(), Options{
				scheduler:  schedulerFor(servicemanager.KindSystemd),
				ConfigPath: testConfigPath(t),
				Mode:       ModeApply, Home: home, Runner: runner, Stdout: &output,
				Sleep: func(d time.Duration) {
					settled += d
					if laterFails {
						// The ledger tears during the settle, after the plan read
						// it: wireVSCode, a later step, fails.
						writeFixture(t, filepath.Join(managedRootForHome(home), vscodeOwnershipName), "{")
					}
				},
			})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("install error = %v, want %q\n%s", err, want, output.String())
			}
			if settled < fleetUnitSettle {
				t.Fatalf("restart verified after %s, want the %s settle", settled, fleetUnitSettle)
			}
			text := output.String()
			if strings.Contains(text, "skip    systemctl --user restart") {
				t.Fatalf("restart failure printed as a skip:\n%s", text)
			}
			failed := strings.Index(text, want)
			if !laterFails && (failed < 0 || !strings.Contains(text[failed:], "zshrc")) {
				t.Fatalf("later steps did not run after the failed restart:\n%s", text)
			}
		})
	}
}
