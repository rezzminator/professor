package chat

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// TestNewSwitchOpensAnUnnamedChatAsThePickerDoes: an unnamed `pfm chat new
// --switch` opens the picker's new-chat row detached where the launch was
// placed and switches to it: unnamed in an ordinary project, under the
// workbench's next name in a workbench, and on a backend that cannot show it
// told how to reach it; an open that fails is one stderr line with its code.
func TestNewSwitchOpensAnUnnamedChatAsThePickerDoes(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		workbench              bool
		createErr              error
		wantCode               int
		wantStdout, wantStderr string
	}{
		{name: "ordinary project", wantStdout: "opened (unnamed) detached\treach it with pfm chat open {socket}\n"},
		{name: "workbench", workbench: true, wantStdout: "opened _SCRIBE:1 detached\treach it with pfm chat open {socket}\n"},
		{
			name: "the open fails", createErr: errors.New("tmux: server refused"), wantCode: 1,
			wantStderr: "pfm chat switch: open detached: tmux: server refused\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := testjail.Fleet(t)
			dir := filepath.Join(root, "shop")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if tc.workbench {
				dir = chatWorkbenchFixture(t, root)
			}
			fake := &fakeOpenTmux{createErr: tc.createErr}
			stubOpenExecutor(t, fake)
			runtime, err := config.RuntimeOrDefault(nil)
			if err != nil {
				t.Fatal(err)
			}
			flags := flag.NewFlagSet("chat new", flag.ContinueOnError)
			flags.String("engine", "", "")
			flags.String("cwd", "", "")
			if err := flags.Parse([]string{"--engine", "cc", "--cwd", dir}); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			launch, _, _ := HoldForSwitch(true, &stdout, &stderr)
			tmux := spawn.BackendChoice{Backend: spawn.BackendTmux}
			code := launch.Unnamed(flags, nil, pfmengine.Claude, dir, 1, tmux)
			code = launch.Finish(context.Background(), code, &runtime)
			socket, cwds := "", make([]string, len(fake.created))
			for index, server := range fake.created {
				socket, cwds[index] = server.Socket, server.CWD
			}
			wantStdout := strings.ReplaceAll(tc.wantStdout, "{socket}", socket)
			if code != tc.wantCode || stdout.String() != wantStdout || stderr.String() != tc.wantStderr ||
				len(fake.created) != 1 || fake.created[0].CWD != dir {
				t.Fatalf("code=%d stdout=%q stderr=%q servers in %q\nwant code=%d stdout=%q stderr=%q one server in %s",
					code, stdout.String(), stderr.String(), cwds, tc.wantCode, wantStdout, tc.wantStderr, dir)
			}
		})
	}
}
