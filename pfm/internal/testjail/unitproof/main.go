// Package main is unitproof, the tool behind scripts/unit-proof.sh: it runs pfm's unit tier with
// every test binary inside a planted hostile host and, on Linux, answers each path syscall the binary makes
// before the kernel runs it, so a reach outside the zones a unit test may touch is judged as it happens.
//
//	unitproof run PFM_DIR [--out DIR] [package…]   the whole proof (run.go), scripts/unit-proof.sh's own call
//	unitproof exec OUT BINARY ARG…                 go test -exec's wrapper: one test binary (wrapper.go)
//	unitproof child BINARY ARG…                    a traced process before its exec (child_linux.go)
//
// Files: run.go the go test run and its zones; ambient.go the hostile environment and its tripwires;
// wrapper.go one binary, whole or split into parts; zones.go what the run writes down for its wrappers and the
// allow file; jailtests.go the jail tests they skip; judge.go the rules a path is judged by and reach.go the calls judged into reach rows, both on any
// platform; verdict.go the run's answer, over events.go its test events and causes.go why a test failed;
// process_linux.go one traced process from its start to the end of all it left behind; tracer_linux.go the
// seccomp supervisor that answers its calls; child_linux.go the filter it installs; task_linux.go what a
// stopped task holds (its memory, directories, image); calls_linux.go, calls_linux_amd64.go and
// calls_linux_arm64.go the traced syscalls; tracer_darwin.go the platform that traces nothing.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

// exitBlind is the exit status of a proof or a wrapper that could not look.
const exitBlind = 2

func main() {
	verb, args := "", []string(nil)
	if len(os.Args) > 1 {
		verb, args = os.Args[1], os.Args[2:]
	}
	switch {
	case verb == "run" && len(args) > 0:
		os.Exit(proveUnits(args[0], args[1:]))
	case verb == "exec" && len(args) > 1:
		os.Exit(runTestBinary(args[0], args[1:]))
	case verb == childVerb && len(args) > 0:
		os.Exit(execFiltered(args))
	}
	fmt.Println(
		"UNIT-PROOF ERROR usage: unitproof run PFM_DIR [--out DIR] [package…] | exec OUT BINARY ARG… | child BINARY ARG…",
	)
	os.Exit(exitBlind)
}

// blind reports on stderr why this process could not look, and answers exitBlind.
func blind(why ...any) int {
	fmt.Fprintln(os.Stderr, append([]any{"UNIT-PROOF ERROR"}, why...)...)
	return exitBlind
}

// childStatus is a finished child's status as a shell reports it: 128 and the signal that ended it.
func childStatus(err error) int {
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
	}
	return deps.ExitCode(err)
}
