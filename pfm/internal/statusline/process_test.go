package statusline

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/engineaccount"
)

// The App Server child drops the pane, points CODEX_HOME at its account and, with an engine
// account, runs under sudo as the account.
func TestAppServerCommandStartsCodexThroughTheEngineAccountDoor(t *testing.T) {
	environ := []string{"HERDR_PANE_ID=w1:p1", "CODEX_HOME=/elsewhere", "KEEP=1"}
	wantEnv := []string{"KEEP=1", "CODEX_HOME=/opt/fixture/home/.codex"}
	for _, test := range []struct {
		name      string
		asAccount bool
		want      []string
	}{
		{"no engine account", false, []string{"/opt/fixture/codex", "app-server"}},
		{"engine account", true, []string{"/usr/bin/sudo", "-n", "-u", "pfm-agent", "--preserve-env=KEEP,CODEX_HOME", "/opt/fixture/codex", "app-server"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.asAccount {
				t.Cleanup(engineaccount.Use(&engineaccount.Pair{
					Account:   engineaccount.Account{Name: "pfm-agent", UID: 7002, GID: 7003},
					LaunchUID: os.Getuid(), Sudo: "/usr/bin/sudo", Pfm: "/opt/fixture/pfm",
				}))
			}
			command, err := appServerCommand(
				context.Background(),
				"/opt/fixture/codex",
				"/opt/fixture/home/.codex",
				environ,
			)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(command.Args, test.want) || command.Path != test.want[0] ||
				!reflect.DeepEqual(command.Env, wantEnv) {
				t.Fatalf(
					"app-server command = %q %q env %q, want %q env %q",
					command.Path,
					command.Args,
					command.Env,
					test.want,
					wantEnv,
				)
			}
		})
	}
}
