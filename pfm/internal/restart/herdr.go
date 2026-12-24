package restart

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

const (
	// herdrStatusBound bounds one `herdr status --json`.
	herdrStatusBound = 5 * time.Second
	// herdrServerVerb is `herdr server`: the server process, and the verb that starts and stops it.
	herdrServerVerb = "server"
)

// herdrStatus is the part of `herdr status --json` the restart reads.
type herdrStatus struct {
	Running bool
	Socket  string
}

// herdrServer drives one Herdr binary's server.
type herdrServer struct {
	serviceTools
	binary string
	logDir string
	env    []string
}

// status asks the binary for its server's state. A non-answer is an error.
func (server herdrServer) status(ctx context.Context) (herdrStatus, error) {
	bounded, cancel := context.WithTimeout(ctx, clock.Bound(herdrStatusBound))
	defer cancel()
	result, err := server.runner.Run(bounded, []string{server.binary, "status", "--json"}, deps.RunOptions{
		Env: server.env, WaitDelay: 2 * time.Second, ProcessGroup: true,
	})
	switch {
	case bounded.Err() != nil:
		return herdrStatus{}, fmt.Errorf("herdr status --json: %w", bounded.Err())
	case err != nil:
		return herdrStatus{}, fmt.Errorf("herdr status --json: %w", err)
	case result.ExitCode != 0:
		return herdrStatus{}, fmt.Errorf("herdr status --json: exit %d: %s",
			result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	var parsed struct {
		Server *struct {
			Running *bool  `json:"running"`
			Socket  string `json:"socket"`
		} `json:"server"`
	}
	if err := json.Unmarshal(result.Stdout, &parsed); err != nil {
		return herdrStatus{}, fmt.Errorf("herdr status --json: malformed status: %w", err)
	}
	if parsed.Server == nil || parsed.Server.Running == nil {
		return herdrStatus{}, errors.New("herdr status --json: no server.running in the answer")
	}
	return herdrStatus{Running: *parsed.Server.Running, Socket: parsed.Server.Socket}, nil
}

// stopped reports whether the server reads stopped: status says not running,
// or status cannot reach a server whose socket file is gone.
func (server herdrServer) stopped(ctx context.Context, socket string) (bool, error) {
	status, err := server.status(ctx)
	if err == nil {
		return !status.Running, nil
	}
	if socket != "" {
		if _, statErr := os.Stat(socket); errors.Is(statErr, fs.ErrNotExist) {
			return true, nil
		}
	}
	return false, err
}

func (server herdrServer) stop(
	ctx context.Context, socket string, tree herdrTree, stopper processStopper,
) (string, error) {
	result, err := server.runner.Run(
		ctx,
		[]string{server.binary, herdrServerVerb, "stop"},
		deps.RunOptions{Env: server.env},
	)
	if err != nil {
		return "", fmt.Errorf("herdr server stop: %w", err)
	}
	done, err := server.waitFor(ctx, serviceStopWithin, func() (bool, error) { return server.stopped(ctx, socket) })
	if err != nil {
		return "", err
	}
	if !done {
		return "", fmt.Errorf("herdr server still running %s after herdr server stop (exit %d: %s)",
			serviceStopWithin, result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	detail := "server stopped; herdr status reads not running"
	if tree.err != nil {
		return "", fmt.Errorf("%s, but the processes it ran are unverified: %w", detail, tree.err)
	}
	return stopOutlivers(ctx, detail, tree.processes, stopper)
}

func (server herdrServer) start(ctx context.Context) (string, error) {
	log, logPath, err := openStartLog(server.logDir, "herdr-server.log")
	if err != nil {
		return "", err
	}
	defer func() { _ = log.Close() }() // the detached server holds its own copy
	process, err := server.runner.Start(ctx, []string{server.binary, herdrServerVerb}, deps.StartOptions{
		Detach: true, Env: server.env, Stdout: log, Stderr: log,
	})
	if err != nil {
		return "", fmt.Errorf("start herdr server: %w", err)
	}
	var last error
	up, err := server.waitFor(ctx, serviceStartWithin, func() (bool, error) {
		status, err := server.status(ctx)
		last = err
		return err == nil && status.Running, nil
	})
	if err != nil {
		return "", err
	}
	if !up {
		return "", fmt.Errorf("herdr server pid %d not running %s after start (last status: %v; log %s)",
			process.Pid(), serviceStartWithin, last, logPath)
	}
	return fmt.Sprintf("server pid %d up; herdr status reads running", process.Pid()), nil
}

// herdrLook is the Herdr server as one plan reads it, once: the binary's name
// and path ("" when it is not on PATH), its status, or why it could not be read.
type herdrLook struct {
	name   string
	binary string
	status herdrStatus
	err    error
}

// lookHerdr reads the Herdr server once per plan: the chats family and the
// Herdr family judge the same answer.
func (finder *discoverer) lookHerdr(ctx context.Context) *herdrLook {
	if finder.herdr != nil {
		return finder.herdr
	}
	look := &herdrLook{name: cmp.Or(finder.deps.HerdrBinary, "herdr")}
	finder.herdr = look
	binary, err := finder.deps.Runner.LookPath(look.name)
	if errors.Is(err, exec.ErrNotFound) {
		return look
	}
	if err != nil {
		look.err = fmt.Errorf("resolve %s: %w", look.name, err)
		return look
	}
	look.binary = binary
	look.status, look.err = finder.herdrServer(binary).status(ctx)
	return look
}

func (finder *discoverer) herdrServer(binary string) herdrServer {
	return herdrServer{
		serviceTools: serviceTools{runner: finder.deps.Runner, clock: finder.deps.Clock},
		binary:       binary, logDir: finder.deps.LogDir, env: finder.deps.Env,
	}
}

// findHerdr is the Herdr family: the server the herdr binary reports. One
// that was not running stays stopped: named, never started.
func (finder *discoverer) findHerdr(ctx context.Context, table processTable, tableErr error) {
	look := finder.lookHerdr(ctx)
	if look.err != nil {
		finder.failed(FamilyHerdr, look.err)
		return
	}
	if look.binary == "" {
		finder.found(FamilyHerdr, "herdr is not installed ("+look.name+" is not on PATH)")
		return
	}
	binary, status, server := look.binary, look.status, finder.herdrServer(look.binary)
	if !status.Running {
		finder.found(FamilyHerdr, binary+" status --json: no server running — it stays stopped")
		name := "herdr server"
		if status.Socket != "" {
			name += " " + status.Socket
		}
		finder.plan.Units = append(finder.plan.Units, Unit{
			Family: FamilyHerdr, Name: name, FoundBy: binary + " status --json",
			Before: "server.running=false", StaysStopped: true,
		})
		return
	}
	finder.found(FamilyHerdr, binary+" status --json: server running on "+status.Socket)
	tree := finder.herdrProcesses(binary, table, tableErr)
	foundBy := fmt.Sprintf("%s status --json; process table: %d process(es), the server and every one under it",
		binary, len(tree.processes))
	if tree.err != nil {
		foundBy = binary + " status --json; the processes it runs are unknown: " + tree.err.Error()
	}
	// What a Herdr server ran (chats, shells, tools) is not this install's
	// launch, so an outliver is stopped by its identity alone.
	stopper := finder.deps.stopper(nil)
	finder.plan.Units = append(finder.plan.Units, Unit{
		Family:  FamilyHerdr,
		Name:    "herdr server " + status.Socket,
		FoundBy: foundBy,
		StopHow: binary + " server stop; verified: herdr status reads not running, and every process it ran " +
			"is gone (one that outlives it: SIGTERM, then SIGKILL)",
		StartHow: binary + " server, detached; verified: herdr status reads running",
		Before:   "server.running=true",
		Stop: func(ctx context.Context) (string, error) {
			return server.stop(ctx, status.Socket, tree, stopper)
		},
		Start: finder.herdrStarted.track(server.start),
	})
}

// openStartLog opens (creating it and its directory) the append-only log a
// process the restart starts detached writes to.
func openStartLog(dir, name string) (*os.File, string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, "", fmt.Errorf("create %s: %w", dir, err)
	}
	path := filepath.Join(dir, name)
	log, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("open %s: %w", path, err)
	}
	return log, path, nil
}
