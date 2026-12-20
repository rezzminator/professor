package hookentry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// secretCommand stores what follows it in a private file; the value is never
// passed to a log, an error text or the model.
const secretCommand = "/secret"

const secretPendingFile = "pending"

// isSecretPrompt reports whether prompt is /secret alone or followed by any
// whitespace (a newline too: the value must never fall through to the model).
func isSecretPrompt(prompt string) bool {
	rest, ok := strings.CutPrefix(strings.TrimSpace(prompt), secretCommand)
	if !ok {
		return false
	}
	first, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || unicode.IsSpace(first)
}

// decodeInterceptPayload decodes the hook payload into payload; ok false
// carries the exit code. An unreadable payload fails open (0), unless it may
// hold a /secret value: that prompt is blocked (2), and the decode error,
// which can quote the payload, is withheld.
func decodeInterceptPayload(stdin io.Reader, stderr io.Writer, payload any) (code int, ok bool) {
	var read bytes.Buffer
	err := json.NewDecoder(io.TeeReader(stdin, &read)).Decode(payload)
	if err == nil {
		return 0, true
	}
	if _, cerr := io.Copy(&read, stdin); cerr == nil && !bytes.Contains(read.Bytes(), []byte(secretCommand)) {
		fmt.Fprintf(stderr, "pfm internal command-intercept: decode hook payload: %v\n", err)
		return 0, false
	}
	fmt.Fprintln(stderr, "pfm internal command-intercept: the hook payload did not decode and may hold a "+
		secretCommand+" value, so the prompt is blocked; the decode error is withheld as it can quote the value")
	return 2, false
}

func secretInterceptBody(
	ctx context.Context,
	step func(string),
	trimmed string,
	stdout io.Writer,
	runtime config.Runtime,
	sessionID string,
) int {
	value := strings.TrimSpace(strings.TrimPrefix(trimmed, secretCommand))
	if value == "" {
		return secretRefused(ctx, stdout, trimmed, "usage: /secret <value>")
	}
	step("store the secret")
	path, err := storeSecret(runtime.Paths.SIDDir, sessionID, value)
	if err != nil {
		return secretRefused(ctx, stdout, trimmed, err.Error())
	}
	message := strings.Join([]string{
		commandStyleScheduled + commandStyleBold + "🔒 Secret stored — the model never saw it" + commandStyleReset,
		commandStyleScheduled + fmt.Sprintf("  %s (%d bytes)", path, len(value)) + commandStyleReset,
		commandStyleMuted + "  Your next message tells the agent where it is." + commandStyleReset,
	}, "\n")
	return blockTypedCommand(ctx, stdout, trimmed, message)
}

// secretRefused blocks the prompt with a red reason that never holds the value.
func secretRefused(ctx context.Context, stdout io.Writer, trimmed, reason string) int {
	recordTypedCommand("secret.refused", secretCommand, reason)
	return blockTypedCommand(ctx, stdout, trimmed,
		commandStyleFailed+commandStyleBold+"✗ Secret not stored — "+reason+commandStyleReset)
}

// secretDir is the session's secret directory; false for a session id that
// is empty or would leave the secrets directory.
func secretDir(sidDir, sessionID string) (string, bool) {
	if sessionID == "" || sessionID != filepath.Base(sessionID) || sessionID == "." || sessionID == ".." {
		return "", false
	}
	return filepath.Join(sidDir, paths.SIDScratchSecrets, sessionID), true
}

// storeSecret writes value to the lowest free secret-{n} of the session's 0700
// dir and queues its path for the next prompt's notice. Errors never hold value.
func storeSecret(sidDir, sessionID, value string) (string, error) {
	dir, ok := secretDir(sidDir, sessionID)
	if !ok {
		return "", errors.New("the hook payload carries no usable session_id")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0o700); err != nil {
			return "", fmt.Errorf("chmod %s: %w", d, err)
		}
	}
	for n := 1; ; n++ {
		path := filepath.Join(dir, fmt.Sprintf("secret-%d", n))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create %s: %w", path, err)
		}
		_, werr := file.WriteString(value)
		if cerr := file.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return "", fmt.Errorf("write %s: %w", path, werr)
		}
		if err := appendSecretPending(dir, path, len(value)); err != nil {
			return "", err
		}
		return path, nil
	}
}

func appendSecretPending(dir, path string, size int) error {
	pending := filepath.Join(dir, secretPendingFile)
	file, err := os.OpenFile(pending, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", pending, err)
	}
	_, werr := fmt.Fprintf(file, "%s\t%d\n", path, size)
	if cerr := file.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write %s: %w", pending, werr)
	}
	return nil
}

// secretPendingNotice emits the one-time UserPromptSubmit context naming the
// files stored since the last prompt, and reports whether it wrote one.
func secretPendingNotice(stdout, stderr io.Writer, runtime config.Runtime, sessionID string) bool {
	dir, ok := secretDir(runtime.Paths.SIDDir, sessionID)
	if !ok {
		return false
	}
	pending := filepath.Join(dir, secretPendingFile)
	raw, err := os.ReadFile(pending)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "pfm internal command-intercept: read %s: %v\n", pending, err)
		}
		return false
	}
	if err := os.Remove(pending); err != nil {
		fmt.Fprintf(stderr, "pfm internal command-intercept: remove %s: %v\n", pending, err)
		return false
	}
	var notices []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		path, size, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		notices = append(notices, fmt.Sprintf("The user stored a secret with /secret; its value never reached you. "+
			"File: %s (%s bytes). Never read, cat, print, grep or echo this file or its value, and never write the value into any file; "+
			"use it only by shell substitution inside a command whose output cannot show it, e.g. "+
			`curl -H "Authorization: Bearer $(cat %s)" … or API_KEY="$(cat %s)" some-tool. `+
			"It lives in temp storage and is gone after a reboot.", path, size, path, path))
	}
	if len(notices) == 0 {
		return false
	}
	response := struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}{}
	response.HookSpecificOutput.HookEventName = "UserPromptSubmit"
	response.HookSpecificOutput.AdditionalContext = strings.Join(notices, "\n\n")
	encoded, err := json.Marshal(response)
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal command-intercept: encode secret notice: %v\n", err)
		return false
	}
	_, _ = fmt.Fprintln(stdout, string(encoded))
	return true
}
