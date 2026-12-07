package spawn

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TestNewSessionSharesTheBornServerWithTheEngineAccount: a chat server born for a launch with an
// engine account lets the account in (tmux server-access) and opens Herdr's socket to the account's
// group; with no account nothing is asked, and a refused grant is a warning, the chat still opening.
func TestNewSessionSharesTheBornServerWithTheEngineAccount(t *testing.T) {
	self, group := os.Getuid(), os.Getgid()
	launching := &engineaccount.Pair{
		Account: engineaccount.Account{Name: "pfm-agent", UID: self + 5, GID: group}, LaunchUID: self,
	}
	for _, test := range []struct {
		name      string
		pair      *engineaccount.Pair
		answer    deps.RunResult
		wantGrant []string
		wantHerdr os.FileMode
		wantWarn  string
	}{
		{"no engine account", nil, deps.RunResult{}, nil, 0o600, ""},
		{"launching user", launching, deps.RunResult{}, []string{"server-access", "-a", "pfm-agent"}, 0o660, ""},
		{
			"grant already held", launching,
			deps.RunResult{ExitCode: 1, Stderr: []byte("user pfm-agent is already added\n")},
			[]string{"server-access", "-a", "pfm-agent"},
			0o660, "",
		},
		{
			"tmux refuses the grant", launching,
			deps.RunResult{ExitCode: 1, Stderr: []byte("unknown command: server-access\n")},
			[]string{"server-access", "-a", "pfm-agent"},
			0o660, "engine account: chat server not shared",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Cleanup(engineaccount.Use(test.pair))
			ctx, recorder := obs.Test(t)
			dir := t.TempDir()
			herdrSocket := filepath.Join(dir, "herdr.sock")
			if err := os.WriteFile(herdrSocket, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(herdrSocket, 0o600); err != nil {
				t.Fatal(err)
			}
			fake := &deps.FakeRunner{}
			var grant []string
			fake.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
				if index := slices.Index(call.Argv, "server-access"); index >= 0 {
					grant = call.Argv[index:]
					return test.answer, nil
				}
				return deps.RunResult{}, nil
			})
			env := &paths.MapEnv{Values: map[string]string{"HERDR_SOCKET_PATH": herdrSocket, paths.EnvHome: dir}}
			err := (TmuxSpawner{TmuxDir: dir, Env: env}).NewSession(pfmtmux.WithClientRunner(ctx, fake), SessionSpec{
				Socket: "share", Session: "share", Window: "w", CWD: dir, Run: "claude",
			})
			if err != nil {
				t.Fatalf("NewSession = %v, want the chat opened", err)
			}
			if !slices.Equal(grant, test.wantGrant) {
				t.Errorf("tmux grant = %q, want %q", grant, test.wantGrant)
			}
			info, err := os.Lstat(herdrSocket)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != test.wantHerdr || int(info.Sys().(*syscall.Stat_t).Gid) != group {
				t.Errorf(
					"Herdr socket %s mode %v, want %v group %d",
					herdrSocket,
					info.Mode().Perm(),
					test.wantHerdr,
					group,
				)
			}
			warned := ""
			for _, record := range recorder.Records() {
				if record.Level == "WARN" && record.Message != "tmux theme at birth skipped: no home" {
					warned = record.Message
				}
			}
			if warned != test.wantWarn {
				t.Errorf("warning = %q, want %q; log: %s", warned, test.wantWarn, recorder.Raw())
			}
		})
	}
}
