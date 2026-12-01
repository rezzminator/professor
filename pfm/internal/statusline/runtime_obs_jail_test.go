//go:build jail

package statusline

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestCommandRunnerOutputRecordsTheCommand proves statusline's production
// command runner is the observed deps.Runner: one comp=runner record per
// Output call with the binary's base name and its exit code.
func TestCommandRunnerOutputRecordsTheCommand(t *testing.T) {
	ctx, recorder := obs.Test(t)
	output, err := commandRunner{}.Output(ctx, "sh", "-c", "echo shape-only; exit 0")
	if err != nil || string(output) != "shape-only\n" {
		t.Fatalf("Output = %q, %v", output, err)
	}
	if _, err := (commandRunner{}).Output(ctx, "sh", "-c", "exit 4"); err == nil {
		t.Fatal("a non-zero exit was not reported")
	}
	records := recorder.Records()
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: %s", len(records), recorder.Raw())
	}
	for index, wantExit := range []float64{0, 4} {
		record := records[index]
		if record.Message != "runner.run" {
			t.Fatalf("record %d = %s, want runner.run", index, record.Message)
		}
		if comp, _ := record.Field(obs.FieldComp); comp != "runner" {
			t.Fatalf("comp = %v, want runner", comp)
		}
		if argv, _ := record.Field("argv"); argv != "sh" {
			t.Fatalf("argv shape = %v, want sh", argv)
		}
		if exit, _ := record.Field(obs.FieldExit); exit != wantExit {
			t.Fatalf("exit = %v, want %v", exit, wantExit)
		}
		if _, found := record.Field(obs.FieldDur); !found {
			t.Fatalf("no dur_ms: %v", record.Fields)
		}
	}

	// A timed-out command takes its whole process group with it: a grandchild
	// holding stdout must neither keep Output blocked nor survive, as the git
	// xcrun shim's real git did. Hold never exits, so an unfixed runner blocks
	// until testwait's hung-only limit fails the test.
	t.Run("deadline kills backgrounded descendants", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
		t.Cleanup(func() {
			if raw, err := os.ReadFile(pidFile); err == nil {
				if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}
		})
		ctx, expire := testwait.Deadline(t)
		done := make(chan error, 1)
		go func() {
			_, err := commandRunner{}.Output(ctx, "sh", "-c",
				"("+testwait.Hold+") & echo $! > '"+pidFile+"'; wait")
			done <- err
		}()
		var pid int
		testwait.Until(t, "the grandchild pid file", func() (bool, string) {
			raw, err := os.ReadFile(pidFile)
			if err != nil || !strings.HasSuffix(string(raw), "\n") {
				return false, "not written"
			}
			pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
			return err == nil, string(raw)
		})
		expire()
		err, _ := testwait.Receive(t, "Output to return once its deadline killed the group", done)
		if err == nil {
			t.Fatal("Output() returned nil after its deadline killed the command")
		}
		testwait.Until(t, "the grandchild to be gone", func() (bool, string) {
			err := syscall.Kill(pid, 0)
			return err == syscall.ESRCH, fmt.Sprintf("kill(%d, 0) = %v", pid, err)
		})
	})
}
