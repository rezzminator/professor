//go:build jail

package deps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestRunProcessGroupGivesTheChildItsOwnGroup proves RunOptions.ProcessGroup
// starts the child in a process group of its own, so a terminal's Ctrl-C to
// the caller's group never reaches it, and RunOptions.Setsid in a session of
// its own as well, with no controlling terminal; without either the child
// shares the caller's group and session.
func TestRunProcessGroupGivesTheChildItsOwnGroup(t *testing.T) {
	procRoot := paths.SystemProcRoot()
	if _, err := os.Stat(filepath.Join(procRoot, "self", "stat")); err != nil {
		t.Skipf("no /proc to read a child's process group: %v", err)
	}
	argv := []string{"sh", "-c", `read -r _ _ _ _ pgid sid _ <"$1/$$/stat"; echo "$$ $pgid $sid"`, "sh", procRoot}
	for _, opts := range []RunOptions{{ProcessGroup: true}, {Setsid: true}, {}} {
		own := opts.ProcessGroup || opts.Setsid
		result, err := RealRunner{}.Run(context.Background(), argv, opts)
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("%+v: run err %v exit %d stderr %q", opts, err, result.ExitCode, result.Stderr)
		}
		fields := strings.Fields(string(result.Stdout))
		if len(fields) != 3 {
			t.Fatalf("%+v: output %q, want pid, pgid and sid", opts, result.Stdout)
		}
		if sessionLeader := fields[0] == fields[2]; sessionLeader != opts.Setsid {
			t.Fatalf("%+v: child pid/pgid/sid %q, want session leader %v", opts, result.Stdout, opts.Setsid)
		}
		pgid, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatalf("%+v: pgid %q: %v", opts, fields[1], err)
		}
		if leader := fields[0] == fields[1]; leader != own || !own && pgid != syscall.Getpgrp() {
			t.Fatalf("%+v: child pid/pgid/sid %q, caller pgid %d", opts, result.Stdout, syscall.Getpgrp())
		}
	}
}

// TestRunCancelKillsAGroupThatIsForking proves the group kill of a cancelled run leaves no member
// behind, one being forked at that instant included: a missed child holds the output pipe, so Run
// would never return. The cancel lands after a different number of children each round.
func TestRunCancelKillsAGroupThatIsForking(t *testing.T) {
	script := `i=0; while [ $i -lt 64 ]; do ` + testwait.Hold + ` & i=$((i+1)); ` +
		`[ $i -eq "$2" ] && echo $$ >"$1"; done; wait`
	for round := range 50 {
		started := filepath.Join(t.TempDir(), "started")
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan error, 1)
		var result RunResult
		go func() {
			var err error
			argv := []string{"sh", "-c", script, "sh", started, strconv.Itoa(round%20 + 1)}
			result, err = RealRunner{}.Run(ctx, argv, RunOptions{ProcessGroup: true})
			finished <- err
		}()
		pgid := 0
		testwait.Until(t, "the shell to be forking its children", func() (bool, string) {
			data, err := os.ReadFile(started)
			if err == nil && strings.HasSuffix(string(data), "\n") {
				pgid, err = strconv.Atoi(strings.TrimSpace(string(data)))
			}
			return pgid > 0, fmt.Sprintf("round %d: %q, %v", round, data, err)
		})
		t.Cleanup(func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
		cancel()
		if err, _ := testwait.Receive(t, "Run to return once its group was killed", finished); err != nil ||
			result.ExitCode != -1 {
			t.Fatalf("round %d: Run() = exit %d, %v, want exit -1 by signal", round, result.ExitCode, err)
		}
		testwait.Until(t, "no process of the group to stay alive", func() (bool, string) {
			signal := syscall.Kill(-pgid, 0)
			return GroupGone(pgid, signal), fmt.Sprintf("round %d: signal 0 to group %d = %v", round, pgid, signal)
		})
	}
}
