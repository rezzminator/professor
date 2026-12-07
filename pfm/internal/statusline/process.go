package statusline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/engineaccount"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// SpawnDetached starts one refresher as a new session and releases the child,
// args following its flag (the paced worker's chat key). The render path never
// waits for credentials, networks, or App Server startup, and a caller killed
// mid-render never reaches the child. runner is the deps.Runner seam; nil
// defaults to obs.Runner(deps.RealRunner{}).
func SpawnDetached(kind RefreshKind, runner deps.Runner, args ...string) (returnErr error) {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve pfm executable: %w", err)
	}
	argument := ""
	switch kind {
	case RefreshKindCodex:
		argument = "--refresh-gpt"
	case RefreshKindPaced:
		argument = "--paced"
	default:
		return fmt.Errorf("unknown statusline refresher %q", kind)
	}
	if runner == nil {
		runner = obs.Runner(deps.RealRunner{})
	}
	// Stdin/Stdout/Stderr left unset: a detached Start child defaults to the
	// null device, the same /dev/null this refresher wired explicitly before
	// this seam.
	process, err := runner.Start(
		context.Background(),
		append([]string{executable, "statusline", argument}, args...),
		deps.StartOptions{Detach: true},
	)
	if err != nil {
		return fmt.Errorf("start detached %s refresher: %w", kind, err)
	}
	if err := process.Release(); err != nil {
		return fmt.Errorf("release detached %s refresher: %w", kind, err)
	}
	return nil
}

// ReadCodexRateLimitsWithBinary uses the machine-configured Codex command.
func ReadCodexRateLimitsWithBinary(ctx context.Context, binary string) ([]byte, error) {
	return ReadCodexRateLimitsWithBinaryAtHome(ctx, binary, "")
}

// ReadCodexRateLimitsWithBinaryAtHome reads one configured Codex account. An
// explicit home keeps multi-account limits isolated from the caller's own
// CODEX_HOME.
func ReadCodexRateLimitsWithBinaryAtHome(ctx context.Context, binary, codexHome string) ([]byte, error) {
	if binary == "" {
		binary = pfmengine.MustLookup(pfmengine.Codex).Binary
	}
	path, err := deps.Resolve(binary)
	if err != nil {
		return nil, fmt.Errorf("resolve Codex binary %q: %w", binary, err)
	}
	child, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	command, err := appServerCommand(child, path, codexHome, os.Environ())
	if err != nil {
		return nil, err
	}
	return readCodexRateLimitsCommand(child, command)
}

// appServerCommand is the Codex App Server child at path over environ, through the engine account
// door: it is a Codex process.
func appServerCommand(ctx context.Context, path, codexHome string, environ []string) (*exec.Cmd, error) {
	// The App Server runs no turn: it is never the chat bound to the parent's Herdr pane.
	env := herdr.StripPane(environ)
	if codexHome != "" {
		env = replaceCommandEnv(env, "CODEX_HOME", codexHome)
	}
	argv, err := engineaccount.Argv([]string{path, "app-server"}, env)
	if err != nil {
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	command.Env = env
	return command, nil
}

func replaceCommandEnv(environment []string, name, value string) []string {
	prefix := name + "="
	replaced := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if !strings.HasPrefix(entry, prefix) {
			replaced = append(replaced, entry)
		}
	}
	return append(replaced, prefix+value)
}

func readCodexRateLimitsCommand(ctx context.Context, command *exec.Cmd) ([]byte, error) {
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open App Server stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open App Server stdout: %w", err)
	}
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Start(); err != nil {
		obs.StartFailed(ctx, command.Args, err)
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	// The App Server is a direct process door until it migrates behind
	// deps.Runner: its start and exit are recorded here, once each.
	finish := obs.Started(ctx, command.Args, command.Process.Pid)
	wait := func() error { err := command.Wait(); finish(err); return err }
	payload := strings.Join([]string{
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"clientInfo":{"name":"statusline","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"initialized","params":null}`,
		`{"jsonrpc":"2.0","id":1,"method":"account/rateLimits/read","params":null}`,
	}, "\n") + "\n"
	if _, err := io.WriteString(stdin, payload); err != nil {
		_ = stdin.Close()
		_ = command.Process.Kill()
		_ = wait()
		return nil, fmt.Errorf("write App Server handshake: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		var envelope struct {
			ID json.RawMessage `json:"id"`
		}
		if json.Unmarshal(line, &envelope) == nil && string(envelope.ID) == "1" {
			_ = stdin.Close()
			_ = command.Process.Kill()
			_ = wait()
			return append(line, '\n'), nil
		}
	}
	_ = stdin.Close()
	if err := scanner.Err(); err != nil {
		_ = command.Process.Kill()
		_ = wait()
		return nil, fmt.Errorf("read App Server response: %w", err)
	}
	waitErr := wait()
	return nil, fmt.Errorf(
		"command from App Server returned no id=1 response: wait=%v stderr=%s",
		waitErr,
		strings.TrimSpace(stderr.String()),
	)
}
