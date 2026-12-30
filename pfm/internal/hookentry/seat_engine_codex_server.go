package hookentry

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/deps"
)

// codexServerVerb starts a Codex app server.
const codexServerVerb = "app-server"

// codexServer reports whether args start the app server crosschat gives a Codex chat of its own beside the
// chat's screen, a second start of the same program in the same pane: it is no chat and takes no seat.
func codexServer(args []string) bool {
	at := slices.Index(args, codexServerVerb)
	return at >= 0 && slices.Contains(args[at:], "--listen") && !slices.Contains(args[:at], "--")
}

// becomeCodexServer makes this process that server, with what pfm's launch line sets at a process's start where
// pfm plans the chat: Codex refuses a screen's other flags before its app-server.
func (birth seatBirth) becomeCodexServer(runner deps.Runner, args []string, plan chatrouter.SeatPlan) error {
	path, err := runner.LookPath(birth.recipe.Binary)
	if err != nil {
		return fmt.Errorf("find %s: %w", birth.recipe.Binary, err)
	}
	argv := slices.Concat([]string{birth.recipe.Binary}, codexServerFlags(plan.Args), args)
	host := action.WithoutOMPToolShell(claudelaunch.WithoutCodexToolShell(os.Environ()))
	environ := append(birth.run.Environ(host), plan.Env...)
	if err := LaunchExec(path, argv, environ); err != nil {
		return fmt.Errorf("start %s %s: %w", birth.recipe.Binary, codexServerVerb, err)
	}
	return nil
}

// codexConfigFlag gives a Codex process one config value.
const codexConfigFlag = "--config"

// codexServerFlags is what of a screen's args a Codex process reads at its start.
func codexServerFlags(args []string) []string {
	var flags []string
	for index := 0; index < len(args) && args[index] != "--"; index++ {
		name, _, joined := strings.Cut(args[index], "=")
		switch name {
		case "-c", codexConfigFlag, "--enable", "--disable":
			flags = append(flags, args[index])
			if !joined && index+1 < len(args) && args[index+1] != "--" {
				index++
				flags = append(flags, args[index])
			}
		case "--strict-config", "--dangerously-bypass-hook-trust":
			flags = append(flags, args[index])
		}
	}
	return flags
}
