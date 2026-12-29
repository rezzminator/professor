package testjail

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// A test binary built with the jail tag (or the e2e or journey suite's) runs only in the fence, or on
// a GitHub-hosted CI runner. On a real machine such a test reaches that machine's tmux, git and pfm
// state: a host run on 2026-10-31 overwrote the operator's live pfm.db. Started anywhere else, it
// re-runs its package in the fence and never runs a test where it was started. A unit binary, built
// without those tags, runs anywhere, inside the unit net (unitnet.go). PFM_TEST_TIER=unit makes a tagged
// binary run its unit half inside that net (tier.go), never where it could not run before.
const (
	fenceMarker   = "/.dockerenv" // exists only inside a container: an exported variable alone never passes
	fenceLauncher = ".claude/scripts/dev.sh"
)

// admitted is the one decision whether a suite may run here: PFM_DEV_FENCE=1 inside a container
// (marker present), or a GitHub-hosted runner. scripts/platform.sh's platform_in_fence applies
// the same rule for the shell.
func admitted(env paths.Env, marker string) bool {
	_, err := os.Stat(marker)
	inFence := err == nil && env.Get(paths.EnvDevFence) == "1"
	onHostedRunner := env.Get("GITHUB_ACTIONS") == "true" && env.Get("RUNNER_ENVIRONMENT") == "github-hosted"
	return inFence || onHostedRunner
}

// runsHere is the guard's one decision: a unit binary runs on any host; every other binary runs only
// where admitted holds, and Run re-runs it in the fence elsewhere.
func runsHere(unit bool, env paths.Env, marker string) bool {
	return unit || admitted(env, marker)
}

// guardRun is Run's first act: a tier that is none runs nothing, and a binary that may not run here runs its
// package in the fence. here is whether Run goes on; else code is its answer.
func guardRun(tier binaryTier) (code int, here bool) {
	if tier.err != nil {
		warnSetup("%v", tier.err)
		return 1, false
	}
	if !runsHere(tier.unitBinary, paths.OSEnv{}, fenceMarker) {
		return runInFence(tier), false
	}
	return 0, true
}

// Disposable reports whether this process runs on a machine a suite may treat as throwaway, by
// admitted's rule. The journey suite drives the owner's real paths with no jail: it starts only where
// this holds and refuses everywhere else.
func Disposable() bool { return admitted(paths.OSEnv{}, fenceMarker) }

// hostPathFlags name files on the starting machine, which the fence cannot see.
var hostPathFlags = []string{
	"-test.testlogfile", "-test.gocoverdir", "-test.coverprofile", "-test.outputdir",
	"-test.cpuprofile", "-test.memprofile", "-test.blockprofile", "-test.mutexprofile", "-test.trace",
}

// fenceArgs keeps the test binary's flags the fence can honour, dropping those that name host paths.
func fenceArgs(args []string) []string {
	kept := make([]string, 0, len(args))
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		drop := false
		for _, flag := range hostPathFlags {
			if name == flag || name == "-"+flag {
				drop = true
				break
			}
		}
		if !drop {
			kept = append(kept, arg)
		}
	}
	return kept
}

// fenceCommand is the go test of the package directory rel in the fence, built with this binary's own tags: built
// without them the package holds none of the tests its -test.run names, and running nothing is green.
func fenceCommand(rel, tags string, args []string) string {
	command := "cd " + cmdparse.Quote(rel) + " && go test -count=1"
	if tags != "" {
		command += " -tags " + cmdparse.Quote(tags)
	}
	command += " . -args"
	for _, arg := range fenceArgs(args) {
		command += " " + cmdparse.Quote(arg)
	}
	return command
}

// runInFence re-runs this binary's package, with its tier's build tags, through `dev.sh iso run` and returns its exit
// code. It never runs a test here: with no fence to reach, it refuses.
func runInFence(tier binaryTier) int {
	tags := tier.tags
	if tags == "" {
		return refuseHost("this binary records no build tags: re-run without them it would hold none of its tests")
	}
	pkgDir, err := os.Getwd() // go test starts a test binary in its package directory
	if err != nil {
		return refuseHost("package directory unknown: %v", err)
	}
	root := pkgDir
	for {
		if _, statErr := os.Stat(filepath.Join(root, fenceLauncher)); statErr == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return refuseHost("no %s above %s to reach the fence through", fenceLauncher, pkgDir)
		}
		root = parent
	}
	rel, err := filepath.Rel(root, pkgDir)
	if err != nil {
		return refuseHost("package %s outside checkout %s: %v", pkgDir, root, err)
	}
	warnSetup("no test runs on this machine — running %s in the fence", rel)
	process, err := deps.RealRunner{}.Start(
		context.Background(),
		[]string{"bash", filepath.Join(root, fenceLauncher), "iso", "run", fenceCommand(rel, tags, os.Args[1:])},
		deps.StartOptions{Dir: root, Stdout: os.Stdout, Stderr: os.Stderr},
	)
	if err != nil {
		return refuseHost("could not start the fence: %v", err)
	}
	if err := process.Wait(); err != nil {
		if code := deps.ExitCode(err); code > 0 {
			return code
		}
		return refuseHost("could not run the fence: %v", err)
	}
	return 0
}

func refuseHost(format string, args ...any) int {
	warnSetup("REFUSED — pfm tests run only in the fence (dev.sh iso test pfm); "+format, args...)
	return 1
}

// childCoverageLine is the summary line a coverage build of a test binary (go test -cover, dev.sh iso
// cover) prints after every run, its re-exec children's included.
var childCoverageLine = regexp.MustCompile(`(?m)^coverage: [^\n]*\n`)

// ChildOutput is a re-exec of the test binary's output as an uninstrumented build prints it: a test
// comparing its child's whole output reads it through here, so a coverage run asserts the same text.
func ChildOutput(output []byte) string {
	return childCoverageLine.ReplaceAllString(string(output), "")
}
