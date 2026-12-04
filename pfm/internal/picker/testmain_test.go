package picker

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/kill"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) {
	if len(os.Args) >= 5 && os.Args[len(os.Args)-4] == "chat" && os.Args[len(os.Args)-3] == "end" &&
		os.Args[len(os.Args)-2] == "--native-end-worker" {
		marker := os.Getenv("PFM_PICKER_END_WORKER")
		if marker == "" {
			fmt.Fprintln(os.Stderr, "unowned picker end worker")
			os.Exit(2)
		}
		if err := os.WriteFile(
			marker+".tmp",
			[]byte(fmt.Sprintf("%d %s", os.Getpid(), os.Args[len(os.Args)-1])),
			0o600,
		); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if err := os.Rename(marker+".tmp", marker); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	if at := slices.Index(os.Args, "kill-exit"); at > 0 && os.Args[at-1] == "internal" {
		os.Exit(runKillExitFinisher(os.Args[at+1:]))
	}
	os.Exit(testjail.Run(m))
}

// runKillExitFinisher is the detached exit finisher a picker kill spawns:
// os.Executable is this test binary, so it answers `pfm internal kill-exit`
// itself, running the real kill.Finisher the way pfm's own entry does, then
// writes the outcome to the marker PFM_PICKER_KILL_EXIT_DONE names.
func runKillExitFinisher(args []string) int {
	marker := os.Getenv("PFM_PICKER_KILL_EXIT_DONE")
	if marker == "" {
		fmt.Fprintln(os.Stderr, "unowned picker kill-exit finisher")
		return 2
	}
	// This child stands in for pfm, which runs the real tmux; it exits when done.
	deps.AllowInTest("tmux")
	flags := flag.NewFlagSet("kill-exit", flag.ContinueOnError)
	var exit kill.ExitArgs
	engine := flags.String("engine", "", "")
	flags.StringVar(&exit.ID, "id", "", "")
	flags.StringVar(&exit.DataPath, "path", "", "")
	flags.StringVar(&exit.SocketPath, "socket", "", "")
	flags.StringVar(&exit.SocketName, "socket-name", "", "")
	flags.StringVar(&exit.PaneID, "pane", "", "")
	outcome := "ok"
	err := flags.Parse(args)
	if err == nil {
		exit.Engine, err = pfmengine.Parse(*engine)
	}
	var resolved paths.Values
	if err == nil {
		resolved, err = paths.Resolve()
	}
	var database *store.Store
	if err == nil {
		database, err = store.Open()
	}
	if err == nil {
		var finisher *kill.Finisher
		finisher, err = kill.NewFinisher(database, kill.Dependencies{
			Log: os.Stderr, Paths: resolved, ClaudeRoots: resolved.Roots[pfmengine.Claude],
		})
		if err == nil {
			err = finisher.Run(context.Background(), exit)
		}
		if closeErr := database.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		outcome = err.Error()
	}
	if err := os.WriteFile(marker+".tmp", []byte(outcome), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if err := os.Rename(marker+".tmp", marker); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return 0
}
