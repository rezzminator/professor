package hookentry

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// herdrShellResumeOMP is the shim's `omp` for the one line Herdr's restore types: `omp --resume={session file}`.
const herdrShellResumeOMP = "resume-omp"

// herdrShellOMP is `pfm internal herdr-shell resume-omp --resume={session file}`: this process becomes the chat's
// seat host when pfm holds a seat of it (chat.ResumeRestoredOMP), else omp with the line as typed, so exactly one
// omp opens the chat.
func herdrShellOMP(
	ctx context.Context, args []string, stdout, stderr io.Writer, runtime config.Runtime, env paths.Env,
	runner deps.Runner,
) int {
	const verb = herdrShellCommand + " " + herdrShellResumeOMP
	file, resumes := "", false
	if len(args) == 1 {
		file, resumes = strings.CutPrefix(args[0], action.OMPResumeFlag+"=")
	}
	if !resumes {
		fmt.Fprintf(stderr, "%s: arguments %q, want one %s={session file}\n", verb, args, action.OMPResumeFlag)
		return 2
	}
	if session := gather.OMPChatOfFile(runtime.Paths.Roots[pfmengine.OMP], file); session != "" {
		start := chatrouter.NewVerbs(&runtime, obs.Runner(runner), env, stderr).RestoredStart()
		if handled, code := chat.ResumeRestoredOMP(ctx, session, start, stdout, stderr, runtime); handled {
			return code
		}
	}
	name := pfmengine.MustLookup(pfmengine.OMP).Binary
	binary := runtime.Config.OMP.Binary
	if binary == "" {
		binary = name
	}
	path, err := obs.Runner(runner).LookPath(binary)
	if err == nil {
		err = LaunchExec(path, append([]string{name}, args...), os.Environ())
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: start omp: %v\n", verb, err)
		return 1
	}
	return 0
}
