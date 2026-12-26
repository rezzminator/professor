//go:build jail

package herdr

// The signal law: a re-executed test binary must really die by a second SIGTERM while still unwinding.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const indicatorsSignalHelperEnv = "PFM_HERDR_INDICATORS_SIGNAL_HELPER"

// The first SIGTERM cancels the painter; one still unwinding is killed by the next, never left running.
func TestIndicatorsEntrySecondSignalKillsAPainterStillUnwinding(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), os.Args[0],
		"-test.run=^TestIndicatorsEntrySignalHelper$")
	cmd.Env = append(os.Environ(), indicatorsSignalHelperEnv+"=1")
	stdout := got(cmd.StdoutPipe())(t)
	must(t, cmd.Start())
	exited := make(chan error, 1)
	lines := bufio.NewScanner(stdout)
	if !scanTo(lines, "painting") {
		_ = cmd.Process.Kill()
		t.Fatalf("helper did not start painting: %q %v", lines.Text(), lines.Err())
	}
	must(t, cmd.Process.Signal(syscall.SIGTERM))
	if !scanTo(lines, "cancelled") {
		_ = cmd.Process.Kill()
		t.Fatalf("first SIGTERM did not cancel the painter: %q %v", lines.Text(), lines.Err())
	}
	go func() { exited <- cmd.Wait() }()
	// The next signal goes out on every look, until one lands after the reset.
	testwait.Until(t, "the helper was killed by a later SIGTERM", func() (bool, string) {
		select {
		case err := <-exited:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
				t.Fatalf("helper exit = %v, want killed by the second SIGTERM", err)
			}
			return true, "exited"
		default:
			_ = cmd.Process.Signal(syscall.SIGTERM)
			return false, "a painter still unwinding survived repeated SIGTERMs: every later signal was swallowed"
		}
	})
}

// scanTo reads until want: the helper's test binary may print lines of its own first.
func scanTo(lines *bufio.Scanner, want string) bool {
	for lines.Scan() {
		if lines.Text() == want {
			return true
		}
	}
	return false
}

// The helper process of the signal test: a painter that, once cancelled, never returns.
func TestIndicatorsEntrySignalHelper(t *testing.T) {
	if os.Getenv(indicatorsSignalHelperEnv) != "1" {
		return // runs only as the signal test's helper process
	}
	values, err := paths.Resolve()
	if err != nil {
		t.Fatalf("resolve the helper's jail: %v", err)
	}
	env := &paths.MapEnv{HomeDir: values.Home, Values: map[string]string{EnvSocket: "/run/herdr.sock"}}
	IndicatorsEntry(io.Discard, env, func(ctx context.Context, _, _ string, _ io.Writer) error {
		_, _ = os.Stdout.WriteString("painting\n")
		<-ctx.Done()
		_, _ = os.Stdout.WriteString("cancelled\n")
		select {} // a restore that never ends
	})
	os.Exit(3)
}
