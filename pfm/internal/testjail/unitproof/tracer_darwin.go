package main

import (
	"context"
	"os"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// tracesCalls: macOS lets no unprivileged process answer another's syscalls, so the tier runs there in the
// ambient alone and its verdict says so.
const (
	tracesCalls = false
	platform    = "darwin"
	childVerb   = "child"
)

var processRoot = paths.SystemProcRoot()

func (w *wrapped) process(_ string, argv []string, stdout, stderr *os.File) (int, error) {
	process, err := deps.RealRunner{}.Start(context.Background(), argv, deps.StartOptions{
		Env: w.env, Stdin: os.Stdin, Stdout: stdout, Stderr: stderr,
	})
	if err != nil {
		return exitBlind, err
	}
	return childStatus(process.Wait()), nil
}

func execFiltered([]string) int {
	return blind("no syscall filter on", platform)
}
