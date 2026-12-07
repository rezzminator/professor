package restart

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// TestProcessStopTrustsTheEngineAccountPair: with an engine account set, a process of the
// account stops like the launching user's; a third user's still never is signalled.
func TestProcessStopTrustsTheEngineAccountPair(t *testing.T) {
	for _, tc := range []struct {
		name    string
		account int
		want    string
		signals int
	}{
		{"account owns it", foreignUID, "", 1},
		{"third user", foreignUID + 1, "pid 29 identity changed before signal", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(engineaccount.Use(&engineaccount.Pair{
				Account:   engineaccount.Account{Name: "pfm-agent", UID: tc.account, GID: 7003},
				LaunchUID: 0,
			}))
			proc := process{PID: 29, Argv: []string{"/opt/pfm/bin/pfm", "mcp", "serve"}, Start: 5}
			kernel := newKernel(proc)
			kernel.foreign[29] = true
			finder := &discoverer{deps: testDeps(t, &hostRunner{}, kernel, &fakeFleet{})}
			_, err := finder.processUnit(FamilyMCPDaemon, "pfm mcp serve", proc).Stop(context.Background())
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tc.want || len(kernel.sent()) != tc.signals {
				t.Fatalf("error=%q signals=%v, want %q and %d signals", got, kernel.sent(), tc.want, tc.signals)
			}
		})
	}
}
