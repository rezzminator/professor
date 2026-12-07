package codexappendix

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

func TestOfflineUnregisterPreservesPersonalConfigAndSymlink(t *testing.T) {
	account := t.TempDir()
	physical := filepath.Join(account, "personal.toml")
	raw := "# keep this comment\nmodel='personal-model'\n[features]\nhooks=false\n[hooks.state.\"owned.path:key\"]\nenabled=true\ntrusted_hash='sha256:owned'\n[hooks.state.personal]\nenabled=false\ntrusted_hash='sha256:personal'\n"
	if err := os.WriteFile(physical, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(account, "config.toml")
	if err := os.Symlink(physical, path); err != nil {
		t.Fatal(err)
	}
	writeReceiptFile(t, account, `{"owned.path:key": "sha256:owned"}`)
	if err := UnregisterHookTrust(account); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "sha256:owned") || !strings.Contains(string(got), "sha256:personal") ||
		!strings.HasPrefix(string(got), "# keep this comment\nmodel='personal-model'\n") {
		t.Fatalf("cleanup changed personal settings: %s", got)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("config symlink replaced")
	}
	if err := UnregisterHookTrust(account); err != nil {
		t.Fatalf("repeated cleanup: %v", err)
	}
}

func TestTrustCleanupRejectsUnsafeInlineLayout(t *testing.T) {
	raw := "[hooks]\nstate={owned={enabled=true,trusted_hash='hash'},personal={enabled=false}}\n"
	if _, err := removeRecordedTrust(raw, map[string]string{"owned": "hash"}); err == nil {
		t.Fatal("unsafe mixed inline edit accepted")
	}
}

// A receipt holding JSON null decodes to a nil map. The cleanup must read it
// as "nothing recorded" and retire the receipt, never panic on it.
func TestNullReceiptFailsWithoutPanic(t *testing.T) {
	account := t.TempDir()
	writeReceiptFile(t, account, "null")
	if err := UnregisterHookTrust(account); err != nil {
		t.Fatalf("cleanup over a null receipt: %v", err)
	}
	if _, err := os.Stat(hookReceiptPath(account)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("null receipt survived cleanup: %v", err)
	}
}

// The app-server is a Codex process: with an engine account it starts under sudo as the account.
func TestAppServerRunnerStartsCodexThroughTheEngineAccountDoor(t *testing.T) {
	argv := []string{"/opt/fixture/codex", "app-server"}
	env := []string{"CODEX_HOME=/opt/fixture/home/.codex"}
	for _, test := range []struct {
		name      string
		asAccount bool
		want      []string
	}{
		{"no engine account", false, argv},
		{"engine account", true, []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=CODEX_HOME", "/opt/fixture/codex", "app-server"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				t.Cleanup(engineaccount.Use(&engineaccount.Pair{
					Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
					LaunchUID: os.Getuid(), Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
				}))
			}
			fake := &deps.FakeRunner{}
			fake.ScriptStart(nil, 4242, nil, nil)
			ctx := WithAppServerRunner(context.Background(), fake)
			if _, err := appServerRunner(ctx).Start(ctx, argv, deps.StartOptions{Env: env}); err != nil {
				t.Fatal(err)
			}
			if starts := fake.Starts(); len(starts) != 1 || !reflect.DeepEqual(starts[0].Argv, test.want) {
				t.Fatalf("app-server starts = %+v, want %q", starts, test.want)
			}
		})
	}
}
