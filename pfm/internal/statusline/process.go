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

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/statusline/source"
)

// SpawnDetached starts one detached process of pfm as a new session and releases the child,
// args following its verb and flag (the paced worker's chat key). The render path never
// waits for it, and a caller killed
// mid-render never reaches the child. runner is the deps.Runner seam; nil
// defaults to obs.Runner(deps.RealRunner{}).
func SpawnDetached(kind RefreshKind, runner deps.Runner, args ...string) (returnErr error) {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve pfm executable: %w", err)
	}
	argv, options := []string{executable, "statusline"}, deps.StartOptions{Detach: true}
	switch kind {
	case RefreshKindPaced:
		argv = append(argv, "--paced")
	case RefreshKindSource:
		argv = []string{executable, "internal", source.Verb, "--" + source.DetachedFlag}
		options.Dir = "/" // it outlives the chat's directory
	default:
		return fmt.Errorf("unknown statusline refresher %q", kind)
	}
	if runner == nil {
		runner = obs.Runner(deps.RealRunner{})
	}
	// Stdin/Stdout/Stderr left unset: a detached Start child defaults to the
	// null device, the same /dev/null this refresher wired explicitly before
	// this seam.
	process, err := runner.Start(context.Background(), append(argv, args...), options)
	if err != nil {
		return fmt.Errorf("start detached %s refresher: %w", kind, err)
	}
	if err := process.Release(); err != nil {
		return fmt.Errorf("release detached %s refresher: %w", kind, err)
	}
	return nil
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
	child, cancel := context.WithTimeout(ctx, clock.Bound(25*time.Second))
	defer cancel()
	command := exec.CommandContext(child, path, "app-server")
	// The App Server runs no turn: it is never the chat bound to the parent's Herdr pane.
	command.Env = herdr.StripPane(os.Environ())
	if codexHome != "" {
		command.Env = replaceCommandEnv(command.Env, "CODEX_HOME", codexHome)
	}
	return readCodexRateLimitsCommand(child, command)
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

// appServerErrorText is a JSON-RPC error's message, else the whole error as sent.
func appServerErrorText(raw json.RawMessage) string {
	var refusal struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &refusal) != nil || refusal.Message == "" {
		return string(raw)
	}
	return refusal.Message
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
	// A descendant of the App Server can hold its pipes open past its death.
	command.WaitDelay = clock.Bound(time.Second)
	if err := command.Start(); err != nil {
		obs.StartFailed(ctx, command.Args, err)
		return nil, fmt.Errorf("start Codex App Server: %w", err)
	}
	// The App Server is a direct process door until it migrates behind
	// deps.Runner: its start and exit are recorded here, once each.
	finish := obs.Started(ctx, command.Args, command.Process.Pid)
	wait := func() error { err := command.Wait(); finish(err); return err }
	// Closing both pipes at ctx's end unblocks the read even while a descendant
	// lives on, and the closed stdin ends that descendant's session.
	stop := context.AfterFunc(ctx, func() { _, _ = stdin.Close(), stdout.Close() })
	defer stop()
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
			ID    json.RawMessage  `json:"id"`
			Error *json.RawMessage `json:"error"`
		}
		if json.Unmarshal(line, &envelope) == nil && string(envelope.ID) == "1" {
			_ = stdin.Close()
			_ = command.Process.Kill()
			_ = wait()
			if envelope.Error != nil {
				reason := appServerErrorText(*envelope.Error)
				return nil, fmt.Errorf("rate-limits read refused by the Codex App Server: %s", reason)
			}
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
