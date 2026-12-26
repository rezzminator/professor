package obs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"syscall"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// killableProcess records the kills the wrapper forwards.
type killableProcess struct {
	pid    int
	killed []string
}

func (p *killableProcess) Pid() int       { return p.pid }
func (p *killableProcess) Wait() error    { return nil }
func (p *killableProcess) Release() error { return nil }
func (p *killableProcess) Kill() error    { p.killed = append(p.killed, "kill"); return nil }

func (p *killableProcess) KillGroup() error { p.killed = append(p.killed, "group"); return nil }
func (p *killableProcess) SignalGroup(syscall.Signal) error {
	p.killed = append(p.killed, "signal-group")
	return nil
}
func (p *killableProcess) StdinPipe() (io.WriteCloser, error) { return nil, errors.New("no pipe") }
func (p *killableProcess) StdoutPipe() (io.ReadCloser, error) { return nil, errors.New("no pipe") }

// startRunner is a Runner whose Start hands back a fixed Process.
type startRunner struct {
	deps.FakeRunner
	process deps.Process
}

func (r *startRunner) Start(context.Context, []string, deps.StartOptions) (deps.Process, error) {
	return r.process, nil
}

// One record per Run with the argv SHAPE (base name, argc), exit and dur_ms:
// an argument never reaches the file.
func TestRunnerRunRecordsShapeExitAndDuration(t *testing.T) {
	ctx, recorder := Test(t)
	fake := &deps.FakeRunner{}
	fake.Script([]string{"/usr/bin/git"}, deps.RunResult{ExitCode: 3, Stdout: []byte("out")}, nil)
	result, err := Runner(fake).Run(
		ctx, []string{"/usr/bin/git", "push", "--token", "sk-planted-secret"}, deps.RunOptions{})
	if err != nil || result.ExitCode != 3 || string(result.Stdout) != "out" {
		t.Fatalf("wrapped Run changed the result: %+v err=%v", result, err)
	}
	if len(fake.Calls()) != 1 || len(fake.Calls()[0].Argv) != 4 {
		t.Fatalf("inner runner saw %v, want the untouched argv", fake.Calls())
	}
	wantRecord(t, onlyRecord(t, recorder), "runner.run", slog.LevelInfo,
		fields{FieldComp: "runner", "argv": "git", "argc": float64(4), FieldExit: float64(3), FieldDur: logged})
	noSecrets(t, recorder.Raw(), "planted", "push")
}

// A Runner error (the binary never ran) is an ERROR record, returned unchanged.
func TestRunnerRunFailureToStartIsAnErrorRecord(t *testing.T) {
	ctx, recorder := Test(t)
	_, err := Runner(&deps.FakeRunner{}).Run(ctx, []string{"missing-binary"}, deps.RunOptions{})
	var unscripted deps.UnscriptedError
	if !errors.As(err, &unscripted) {
		t.Fatalf("wrapped Run changed the error: %v", err)
	}
	record := onlyRecord(t, recorder)
	wantRecord(t, record, "runner.run", slog.LevelError, fields{FieldExit: float64(-1)})
	if got, _ := record.Field(FieldErr); got == nil || got == "" {
		t.Fatalf("err field missing: %v", record.Fields)
	}
}

// The started Process logs Wait, Release, Kill and KillGroup as their own
// terminals, each once, each with dur_ms since the start.
func TestRunnerStartRecordsPidAndEveryTerminal(t *testing.T) {
	ctx, recorder := Test(t)
	inner := &killableProcess{pid: 777}
	process, err := Runner(&startRunner{process: inner}).Start(
		ctx, []string{"/opt/claude", "--resume"}, deps.StartOptions{})
	must(t, err)
	if process.Pid() != 777 {
		t.Fatalf("pid = %d, want the inner's 777", process.Pid())
	}
	killer, ok := process.(interface {
		Kill() error
		KillGroup() error
	})
	if !ok {
		t.Fatal("the wrapped process lost Kill/KillGroup")
	}
	if err := errors.Join(process.Wait(), process.Release(), killer.Kill(), killer.KillGroup()); err != nil {
		t.Fatalf("forwarding: %v", err)
	}
	if strings.Join(inner.killed, ",") != "kill,group" {
		t.Fatalf("inner saw %v, want kill then group", inner.killed)
	}
	held := records(t, recorder, 5)
	for index, message := range []string{
		"runner.start", "runner.exit", "runner.release", "runner.kill", "runner.killgroup",
	} {
		if held[index].Message != message {
			t.Fatalf("record %d = %s, want %s", index, held[index].Message, message)
		}
		wantFields(t, held[index], fields{FieldComp: "runner", FieldPID: float64(777)})
		if index > 0 {
			wantFields(t, held[index], fields{FieldDur: logged})
		}
	}
	wantFields(t, held[0], fields{"argv": "claude", "argc": float64(2)})
	wantFields(t, held[1], fields{FieldExit: float64(0)})
}

// A failed Start is ERROR; so is a Wait error that is not the child's own exit.
func TestRunnerStartFailureAndWaitExitError(t *testing.T) {
	ctx, recorder := Test(t)
	fake := &deps.FakeRunner{}
	fake.ScriptStart([]string{"boom"}, 0, nil, errors.New("no such binary"))
	fake.ScriptStart([]string{"waiter"}, 12, errors.New("pipe closed"), nil)
	runner := Runner(fake)
	if _, err := runner.Start(ctx, []string{"boom"}, deps.StartOptions{}); err == nil {
		t.Fatal("wrapped Start swallowed the error")
	}
	process, err := runner.Start(ctx, []string{"waiter"}, deps.StartOptions{})
	must(t, err)
	if err := process.Wait(); err == nil || err.Error() != "pipe closed" {
		t.Fatalf("Wait error changed: %v", err)
	}
	held := records(t, recorder, 3)
	wantRecord(t, held[0], "runner.start", slog.LevelError, nil)
	wantRecord(t, held[2], "runner.exit", slog.LevelError, fields{FieldExit: float64(-1)})
}

// The wrapper hands back exactly the inner process's pipes and logs no access.
func TestRunnerStartedProcessStdinStdoutPipesPassThroughUntouched(t *testing.T) {
	ctx, recorder := Test(t)
	fake := &deps.FakeRunner{}
	stdin := &fakePipeWriter{}
	stdout := io.NopCloser(strings.NewReader("inner stdout"))
	fake.ScriptInteractive([]string{"worker"}, deps.InteractiveScript{Pid: 55, Stdin: stdin, Stdout: stdout})
	process, err := Runner(fake).Start(
		ctx, []string{"worker", "serve"}, deps.StartOptions{StdinPipe: true, StdoutPipe: true})
	must(t, err)
	if got, err := process.StdinPipe(); err != nil || got != stdin {
		t.Fatalf("StdinPipe() = %v, %v; want the inner pipe untouched", got, err)
	}
	if got, err := process.StdoutPipe(); err != nil || got != stdout {
		t.Fatalf("StdoutPipe() = %v, %v; want the inner pipe untouched", got, err)
	}
	noSecrets(t, recorder.Raw(), "runner.stdin", "runner.stdout")
}

type fakePipeWriter struct{}

func (*fakePipeWriter) Write(p []byte) (int, error) { return len(p), nil }
func (*fakePipeWriter) Close() error                { return nil }

func TestRunnerNilNextIsTheRealRunner(t *testing.T) {
	wrapped, ok := Runner(nil).(loggedRunner)
	if !ok {
		t.Fatalf("Runner(nil) = %T", Runner(nil))
	}
	if _, isReal := wrapped.next.(deps.RealRunner); !isReal {
		t.Fatalf("Runner(nil).next = %T, want deps.RealRunner", wrapped.next)
	}
}

// The direct exec doors write the same two records a Runner.Start would, and
// one ERROR runner.start when the start fails.
func TestStartedRecordsADirectDoorLikeAWrappedRunner(t *testing.T) {
	ctx, recorder := Test(t)
	Started(ctx, []string{"/usr/local/bin/codex", "app-server"}, 4242)(nil)
	Started(ctx, []string{"codex"}, 1)(errors.New("signal: killed"))
	StartFailed(ctx, []string{"/bin/codex", "app-server"}, errors.New("permission denied"))
	held := records(t, recorder, 5)
	wantFields(t, held[0], fields{"argv": "codex", "argc": float64(2), FieldPID: float64(4242)})
	wantRecord(t, held[1], "runner.exit", slog.LevelInfo, fields{FieldExit: float64(0), FieldDur: logged})
	wantRecord(t, held[3], "runner.exit", slog.LevelError, fields{FieldExit: float64(-1)})
	wantRecord(t, held[4], "runner.start", slog.LevelError,
		fields{"argv": "codex", FieldErr: "permission denied"})
}

// A child its caller cancelled on purpose answers context.Canceled, which every
// process door records at INFO, never ERROR; a deadline stays ERROR.
func TestRunnerCancelledChildIsNotAnError(t *testing.T) {
	cancelled := fmt.Errorf("run %q: %w", "pfm", context.Canceled)
	for _, row := range []struct {
		name    string
		err     error
		door    func(ctx context.Context, err error)
		message string
		level   slog.Level
		exit    any
	}{
		{"wait cancelled", context.Canceled, waitDoor, "runner.exit", slog.LevelInfo, float64(-1)},
		{"wait deadline", context.DeadlineExceeded, waitDoor, "runner.exit", slog.LevelError, float64(-1)},
		{"run cancelled", cancelled, runDoor, "runner.run", slog.LevelInfo, float64(-1)},
		{"start cancelled", context.Canceled, startDoor, "runner.start", slog.LevelInfo, nil},
		{"direct door cancelled", context.Canceled, directDoor, "runner.exit", slog.LevelInfo, float64(-1)},
		{"direct door start cancelled", context.Canceled, directStartDoor, "runner.start", slog.LevelInfo, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			ctx, recorder := Test(t)
			row.door(ctx, row.err)
			var last Record
			for _, record := range recorder.Records() {
				if record.Message == row.message {
					last = record
				}
			}
			want := fields{FieldErr: row.err.Error()}
			if row.exit != nil {
				want[FieldExit] = row.exit
			}
			wantRecord(t, last, row.message, row.level, want)
		})
	}
}

func waitDoor(ctx context.Context, err error) {
	fake := &deps.FakeRunner{}
	fake.ScriptStart([]string{"pfm"}, 7, err, nil)
	process, startErr := Runner(fake).Start(ctx, []string{"pfm", "doctor"}, deps.StartOptions{})
	if startErr == nil {
		_ = process.Wait()
	}
}

func runDoor(ctx context.Context, err error) {
	fake := &deps.FakeRunner{}
	fake.Script([]string{"pfm"}, deps.RunResult{ExitCode: -1}, err)
	_, _ = Runner(fake).Run(ctx, []string{"pfm", "install"}, deps.RunOptions{})
}

func startDoor(ctx context.Context, err error) {
	fake := &deps.FakeRunner{}
	fake.ScriptStart([]string{"pfm"}, 0, nil, err)
	_, _ = Runner(fake).Start(ctx, []string{"pfm", "doctor"}, deps.StartOptions{})
}

func directDoor(ctx context.Context, err error) {
	Started(ctx, []string{"/usr/local/bin/codex", "app-server"}, 4242)(err)
}

func directStartDoor(ctx context.Context, err error) {
	StartFailed(ctx, []string{"/usr/local/bin/codex", "app-server"}, err)
}
