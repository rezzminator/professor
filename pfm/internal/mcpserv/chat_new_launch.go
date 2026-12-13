package mcpserv

import (
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// newLaunchArgs builds the engine, cwd and account flags of `chat new`. An unset
// engine keeps the caller's unless the workbench disables it; an unset account
// keeps the caller's while the child runs on the caller's engine, since another
// engine's account numbering may not hold that seat, so pfm picks there.
func newLaunchArgs(input NewInput, caller callerIdentity, directory string) (args []string, benchNote string) {
	callerEngine := false // the child runs on the caller's engine
	if input.Engine != "" {
		args = append(args, "--engine", input.Engine)
		callerEngine = caller.valid && input.Engine == string(caller.row.Engine)
	} else if caller.valid && caller.row.Engine != "" {
		bench, found, err := workbench.Nearest(directory)
		if err != nil {
			benchNote = fmt.Sprintf(
				"workbench lookup failed, so the caller's engine %s was kept: %v",
				caller.row.Engine,
				err,
			)
		}
		if err != nil || !found || bench.Err != nil || bench.Enables(caller.row.Engine) {
			args = append(args, "--engine", string(caller.row.Engine))
			callerEngine = true
		}
	}
	if strings.TrimSpace(directory) != "" {
		args = append(args, "--cwd", directory)
	}
	if input.Account != 0 {
		args = append(args, "--account", fmt.Sprint(input.Account))
	} else if callerEngine && caller.row.Account != 0 {
		args = append(args, "--account", fmt.Sprint(caller.row.Account))
	}
	return args, benchNote
}
