package hookentry

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

// launchHelpLimit bounds the wait for Claude Code's help, which takes 0.1 s on an idle machine.
const launchHelpLimit = 10 * time.Second

// launchNamesNewCommand reports that word, a prompt's first by the rule pfm knows (claudelaunch.KindOf), is a
// command this Claude Code lists in its help: one newer than pfm. A help that cannot be read is told, and leaves
// the word a prompt.
func launchNamesNewCommand(ctx context.Context, runner deps.Runner, binary, word string, stderr io.Writer) bool {
	if !claudelaunch.CouldBeCommand(word) {
		return false
	}
	ctx, cancel := clock.WithTimeout(ctx, clock.Real, launchHelpLimit)
	defer cancel()
	result, err := obs.Runner(runner).Run(ctx, []string{binary, helpFlag}, deps.RunOptions{
		Env: append(os.Environ(), "DISABLE_AUTOUPDATER=1"), WaitDelay: time.Second, ProcessGroup: true,
	})
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("exit code %d", result.ExitCode)
	}
	listed := false
	if err == nil {
		listed, err = claudelaunch.HelpLists(string(result.Stdout), word)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm internal launch: cannot tell whether %q is a Claude Code command (%s %s: %v); "+
			"starting it as a chat's prompt\n", word, binary, helpFlag, err)
	}
	return listed
}
