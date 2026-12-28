package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// codexScreenProbeWait bounds the question whether crosschat can run a Codex screen.
const codexScreenProbeWait = 5 * time.Second

// codexScreenNoLine is what `crosschat codex-screen` with no command line says; a crosschat without
// the entry answers that the command is unknown, with the same exit code.
const codexScreenNoLine = "no command line"

// codexLaunchArgv is the command line a Codex launch execs: binary, pfm's own flags, the user's, and
// crosschat's screen in front where pfm added --no-daemon, which it does only to a launch that opens the
// TUI under no transport the user named.
func codexLaunchArgv(binary string, own, args []string, stderr io.Writer, runner deps.Runner) []string {
	argv := slices.Concat([]string{binary}, own, args)
	if slices.Contains(own, pfmengine.CodexNoDaemon) {
		return codexScreen(argv, stderr, runner)
	}
	return argv
}

// codexScreen is argv, a Codex TUI under --no-daemon, run through crosschat on an app server of the
// chat's own, which is how crosschat delivers to a chat nothing was typed into. It is argv itself
// with no crosschat installed, silently, and with one that cannot do it, saying so: no start fails
// for it. crosschat falls back to argv as it is when its server refuses.
func codexScreen(argv []string, stderr io.Writer, runner deps.Runner) []string {
	const prefix = "launch Codex: starting without native message delivery"
	router, err := chatrouter.LocateCrosschat(paths.OSEnv{}, obs.Runner(runner))
	if errors.Is(err, os.ErrNotExist) {
		return argv
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", prefix, err)
		return argv
	}
	ctx, cancel := context.WithTimeout(context.Background(), clock.Bound(codexScreenProbeWait))
	defer cancel()
	result, err := router.Runner.Run(ctx, []string{router.Bin, pfmengine.CodexScreenVerb}, deps.RunOptions{})
	if err == nil && !strings.Contains(string(result.Stderr), codexScreenNoLine) {
		err = fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(string(result.Stderr)))
	}
	if err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		fmt.Fprintf(stderr, "%s: %s runs no %s (%s)\n", prefix, router.Bin, pfmengine.CodexScreenVerb, first)
		return argv
	}
	return append([]string{router.Bin, pfmengine.CodexScreenVerb, "--"}, argv...)
}
