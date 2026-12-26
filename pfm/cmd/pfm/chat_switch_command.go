package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// switchVerb opens every line `pfm chat switch` prints on stderr.
const switchVerb = "pfm chat switch"

// runChatSwitch is `pfm chat switch <target>`: the target chat is shown to the
// person and the calling chat keeps running (chatrouter.Verbs.Switch).
func runChatSwitch(ctx context.Context, args []string, stdout, stderr io.Writer, runtime commandRuntime) int {
	flags := cli.NewFlagSet("chat switch", "usage: pfm chat switch <target>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	var held bytes.Buffer
	line, err := switchTo(ctx, flags.Arg(0), &held, runtime)
	return switchAnswer(line, err, &held, stdout, stderr)
}

// switchTo shows target and is the line saying so: a chat with a window in this terminal's Herdr or tmux is in
// front, any other runs detached and the line says how to reach it.
func switchTo(ctx context.Context, target string, warnings io.Writer, runtime commandRuntime) (string, error) {
	opened, err := chatVerbs(&runtime).Switch(ctx, target)
	for _, warning := range opened.Warnings {
		fmt.Fprintf(warnings, "%s: WARNING: %s\n", switchVerb, warning)
	}
	if err != nil {
		return "", err
	}
	where := cmp.Or(opened.HerdrLocation(), "tmux socket "+filepath.Base(opened.Seat.SocketPath))
	if len(opened.Attach) == 0 {
		return fmt.Sprintf("switched to %s\t%s", opened.Name, where), nil
	}
	return fmt.Sprintf("opened %s detached\t%s", opened.Name,
		joinLines(where, "reach it with pfm chat open "+target)), nil
}

// newSwitch carries `pfm chat new --switch` from its launch to its switch: the launch prints nothing of its
// own, its stderr is held, and finish switches to the chat it started.
type newSwitch struct {
	on             bool
	chat           string // the id of the chat the launch started
	held           bytes.Buffer
	stdout, stderr io.Writer
}

// holdForSwitch is a launch's newSwitch and the writers the launch prints to: with on, nothing on stdout and
// stderr held; without it, the writers as they are.
func holdForSwitch(on bool, stdout, stderr io.Writer) (*newSwitch, io.Writer, io.Writer) {
	launch := &newSwitch{on: on, stdout: stdout, stderr: stderr}
	if !on {
		return launch, stdout, stderr
	}
	return launch, io.Discard, &launch.held
}

// finish ends a launch with its switch and returns the exit code: a launch that failed is one stderr line
// naming its cause and keeps its code.
func (launch *newSwitch) finish(ctx context.Context, code int, runtime commandRuntime) int {
	if !launch.on {
		return code
	}
	if code != 0 {
		message := ""
		if launch.held.Len() == 0 {
			message = fmt.Sprintf("pfm chat new exited %d", code)
		}
		failure := pfmchat.Refusal{Status: pfmcall.StatusError, Code: code, Message: message}
		return switchAnswer("", failure, &launch.held, launch.stdout, launch.stderr)
	}
	line, err := switchTo(ctx, launch.chat, &launch.held, runtime)
	return switchAnswer(line, err, &launch.held, launch.stdout, launch.stderr)
}

// unnamedSwitchFlags are the flags an unnamed `pfm chat new --switch` takes: it opens a fresh chat as a person
// would, so what only a headless launch needs is refused.
var unnamedSwitchFlags = []string{nameFlag, engineFlag, "cwd", "backend", "account", "switch"}

// unnamedRefusal is the first flag, or the prompt, an unnamed `pfm chat new --switch` does not take.
func unnamedRefusal(flags *flag.FlagSet, prompt []string) string {
	refused := ""
	flags.Visit(func(set *flag.Flag) {
		if refused == "" && !slices.Contains(unnamedSwitchFlags, set.Name) {
			refused = "--" + set.Name
		}
	})
	if refused == "" && len(prompt) > 0 {
		refused = "prompt"
	}
	return refused
}

// switchAnswer prints a switch's outcome: its line on stdout and the held
// warnings on stderr, or one stderr line naming the cause with the held lines
// folded in, and the exit code of pfm chat's table (a refusal's own code).
func switchAnswer(line string, err error, held *bytes.Buffer, stdout, stderr io.Writer) int {
	if err == nil {
		if _, err = io.Copy(stderr, held); err == nil {
			_, err = fmt.Fprintln(stdout, line)
		}
		if err == nil {
			return 0
		}
		held.Reset()
	}
	code := spawn.FailureCode(err)
	var refusal pfmchat.Refusal
	if errors.As(err, &refusal) {
		code = cmp.Or(refusal.Code, 1)
	}
	fmt.Fprintf(stderr, "%s: %s\n", switchVerb, joinLines(err.Error(), held.String()))
	return code
}

// joinLines joins the non-blank lines of texts with "; ": a switch's failure is
// one stderr line whatever its steps printed.
func joinLines(texts ...string) string {
	var lines []string
	for _, text := range texts {
		for line := range strings.Lines(text) {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	return strings.Join(lines, "; ")
}
