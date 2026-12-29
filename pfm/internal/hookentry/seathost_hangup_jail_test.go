//go:build jail

package hookentry

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/creack/pty"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// seatHangupRootEnv names the root of the seat host this binary plays before TestMain.
const seatHangupRootEnv = "PFM_SEAT_HANGUP_ROOT"

func init() {
	root := os.Getenv(seatHangupRootEnv)
	if root == "" {
		return
	}
	// This child runs before TestMain, whose jail lifts the product's time limits for a slow machine.
	clock.SetBoundFloor(clock.TestFloor)
	code := SeatHost([]string{"native-seat"}, os.Stdout, os.Stderr, config.Runtime{Paths: paths.Values{
		Home:    root,
		StateDB: os.Getenv(paths.EnvStateDB),
		SIDDir:  filepath.Join(root, "sid"),
		TmuxDir: filepath.Join(root, "tmux"),
	}})
	// The pane's shell may be gone, so the host leaves its own exit status.
	if err := os.WriteFile(filepath.Join(root, "host-exit"), []byte(strconv.Itoa(code)+"\n"), 0o600); err != nil {
		panic(err)
	}
	os.Exit(code)
}

// Jail: the subject is a real controlling terminal, its session leader and the seat host under it. macOS
// revokes the terminal when that leader ends and refuses to watch /dev/tty, so both ends run on both kernels:
// a pane closed at the retry prompt was recorded there as a failed read (macOS CI, 2026-12).
func TestSeatHostPaneClosedAtRetryPrompt(t *testing.T) {
	for _, row := range []struct {
		name        string
		leaderFirst bool
	}{
		{name: "the terminal closes under a living shell"},
		{name: "the shell ends, then the terminal closes", leaderFirst: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			root, environment := testjail.FleetEnv(t)
			testjail.DatabaseFiles(t, root)
			server := newFakeHerdr(t)
			stateDB := filepath.Join(root, "pfm.db")
			db := fleetdb.OpenSharedState(context.Background(), paths.Values{StateDB: stateDB})
			defer func() { _ = db.Close() }()
			if err := db.PutSeat(context.Background(), fleetdb.Seat{
				SeatID: "native-seat", SessionID: "fixture-session", Engine: string(pfmengine.Claude), Backend: "herdr",
				State: "live", HerdrPane: "w6:p3", HerdrSocket: server.path,
			}); err != nil {
				t.Fatal(err)
			}
			run := fleetdb.SeatRun{Binary: filepath.Join(root, "missing-engine"), CWD: root}
			if err := db.WriteSeatRun("native-seat", run); err != nil {
				t.Fatal(err)
			}
			host := filepath.Join(root, "pfm") // a seat host binds only as `pfm`
			if err := os.Symlink(os.Args[0], host); err != nil {
				t.Fatal(err)
			}
			output, err := os.Create(filepath.Join(root, "output"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = output.Close() }()
			master, terminal, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = master.Close() }()
			// The pane's shell stays the host's parent and outlives the hangup signal; it starts the host once
			// Herdr can name it.
			shell := exec.CommandContext(testwait.Context(t), "/bin/sh", "-c",
				`trap "" HUP; read -r go; "$0" internal seat-host native-seat; exit "$?"`, host)
			environment = append(environment,
				seatHangupRootEnv+"="+root,
				paths.EnvProcRoot+"=", // the kernel's own process table
				paths.EnvStateDB+"="+stateDB,
				"HERDR_ENV=1", "HERDR_PANE_ID=w6:p3", "HERDR_WORKSPACE_ID=w6", "HERDR_SOCKET_PATH="+server.path,
				"TMUX=", "CLAUDE_CONFIG_DIR=",
			)
			shell.Env = environment
			shell.Stdin, shell.Stdout, shell.Stderr = terminal, output, output
			shell.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
			if err := shell.Start(); err != nil {
				t.Fatal(err)
			}
			if err := terminal.Close(); err != nil {
				t.Fatal(err)
			}
			server.addShellPane("w6:p3", "native", shell.Process.Pid)
			if _, err := master.WriteString("go\n"); err != nil {
				t.Fatal(err)
			}
			// Herdr reads its pane: macOS holds a session leader's end until the terminal's output is read.
			echo := make([]byte, len("go\r\n"))
			if _, err := io.ReadFull(master, echo); err != nil || string(echo) != "go\r\n" {
				t.Fatalf("terminal echoed %q err=%v", echo, err)
			}
			read := func(name string) string {
				raw, err := os.ReadFile(filepath.Join(root, name))
				if err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				return string(raw)
			}
			testwait.Until(t, "the failed start's retry prompt", func() (bool, string) {
				if exit := read("host-exit"); exit != "" {
					t.Fatalf("the seat host exited %q before its prompt; output=%s", exit, read("output"))
				}
				return strings.Contains(read("output"), "press Enter to retry"), read("output")
			})
			if row.leaderFirst {
				if err := shell.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				_ = shell.Wait() // killed: its status says nothing
			}
			if err := master.Close(); err != nil {
				t.Fatal(err)
			}
			testwait.Until(t, "the seat host's exit", func() (bool, string) {
				return strings.HasSuffix(read("host-exit"), "\n"), read("output")
			})
			if !row.leaderFirst {
				_ = shell.Wait() // the host's own status is judged below
			}
			if exit := read("host-exit"); exit != "129\n" || strings.Contains(read("output"), "read retry choice") {
				t.Fatalf("pane closed at the retry prompt: exit %q, want 129 and no read fault; output=%s",
					exit, read("output"))
			}
			if _, err := db.ReadSeatRun("native-seat"); err != nil {
				t.Fatalf("pane closed at the retry prompt discarded the recipe: %v", err)
			}
		})
	}
}
