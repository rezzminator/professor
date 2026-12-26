//go:build jail

package action

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

type actionTmuxJail struct {
	root    string
	tmuxDir string
	sidDir  string
	home    string
	sockets []string
}

func newActionTmuxJail(t *testing.T) *actionTmuxJail {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux binary is not installed")
	}
	root, err := os.MkdirTemp("/tmp", "cca")
	if err != nil {
		t.Fatal(err)
	}
	jail := &actionTmuxJail{
		root:    root,
		tmuxDir: filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid())),
		sidDir:  filepath.Join(root, "sid"),
		home:    filepath.Join(root, "home"),
	}
	for _, directory := range []string{
		jail.tmuxDir,
		jail.sidDir,
		jail.home,
		filepath.Join(root, "claude"),
		filepath.Join(root, "codex"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", jail.home)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", jail.root)
	t.Setenv("PFM_HOME", jail.home)
	t.Setenv("PFM_CACHE_DB", filepath.Join(root, "pfm-cache.db"))
	t.Setenv("PFM_SID_DIR", jail.sidDir)
	t.Setenv("PFM_CLAUDE_ROOTS", filepath.Join(root, "claude"))
	t.Setenv("PFM_CODEX_ROOT", filepath.Join(root, "codex"))
	t.Setenv("PFM_TMUX_DIR", jail.tmuxDir)
	// A chat server loads the user's ~/.tmux.conf in real life; a fixture must
	// not, or the machine it runs on steers the test.
	t.Cleanup(func() {
		for _, socket := range jail.sockets {
			_ = jail.command("-L", socket, "kill-server").Run()
		}
		if err := os.RemoveAll(jail.root); err != nil {
			t.Errorf("remove action tmux jail: %v", err)
		}
	})
	return jail
}

func (jail *actionTmuxJail) command(arguments ...string) *exec.Cmd {
	command := exec.Command("tmux", arguments...)
	command.Env = append(
		os.Environ(),
		"HOME="+jail.home,
		"TMUX=",
		"TMUX_TMPDIR="+jail.root,
	)
	return command
}

func (jail *actionTmuxJail) start(
	t *testing.T,
	socket, session, command string,
) string {
	t.Helper()
	process := jail.command(
		"-f",
		"/dev/null",
		"-L",
		socket,
		"new-session",
		"-d",
		"-s",
		session,
		command,
	)
	if output, err := process.CombinedOutput(); err != nil {
		t.Fatalf("start %s: %v: %s", socket, err, output)
	}
	jail.sockets = append(jail.sockets, socket)
	return jail.paneID(t, socket)
}

func (jail *actionTmuxJail) paneID(t *testing.T, socket string) string {
	t.Helper()
	output, err := jail.command(
		"-L",
		socket,
		"list-panes",
		"-F",
		"#{pane_id}",
	).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(output))
}

func TestJailedSoloCompetingAttempts(t *testing.T) {
	testjail.TmuxServer(t)
	jail := newActionTmuxJail(t)
	id := "66666666-6666-4666-8666-666666666666"
	duplicateSocket := "cc-700-1-1"
	sharedSocket := "cc-800-1-1"
	jail.start(t, duplicateSocket, "duplicate", testwait.Hold)
	targetPane := jail.start(t, sharedSocket, "shared", testwait.Hold)
	if output, err := jail.command(
		"-L",
		sharedSocket,
		"split-window",
		"-d",
		testwait.Hold,
	).CombinedOutput(); err != nil {
		t.Fatalf("split shared server: %v: %s", err, output)
	}
	for name := range map[string]struct{}{
		duplicateSocket:                 {},
		sharedSocket + "." + targetPane: {},
	} {
		writeActionFile(
			t,
			filepath.Join(jail.sidDir, name),
			"/tx/"+id+".jsonl",
		)
	}
	var stderr bytes.Buffer
	executor, err := New(Dependencies{
		Tmux: TmuxExecutor{
			Binary:  "tmux",
			TmuxDir: jail.tmuxDir,
		},
		Processes: &fakeProcesses{},
		Stderr:    &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	runErrors := make([]error, 2)
	for index := range runErrors {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			runErrors[index] = executor.Solo(
				context.Background(),
				id,
			)
		}()
	}
	wait.Wait()
	for index, runErr := range runErrors {
		if runErr != nil {
			t.Fatalf("solo attempt %d: %v", index, runErr)
		}
	}
	commandTmux := TmuxExecutor{Binary: "tmux", TmuxDir: jail.tmuxDir}
	if state, err := commandTmux.ServerState(context.Background(), duplicateSocket); state != gather.ServerDead {
		t.Fatalf("solo left duplicate standalone server %s: %v", state, err)
	}
	sharedPanes, err := commandTmux.ListPanes(context.Background(), sharedSocket)
	if err != nil || len(sharedPanes) != 1 {
		t.Fatalf("shared panes=%#v err=%v, want one sibling", sharedPanes, err)
	}
}
