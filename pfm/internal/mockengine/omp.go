package mockengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ompInvocation is the omp command line the mock understands: a prompt in
// words, the session it opens and the model it runs on.
type ompInvocation struct {
	prompt, model, thinking       string
	resume, fork, sessionID, mode string
	sessionDir, cwd               string
	print, noSession              bool
}

func parseOMPArgs(args []string) ompInvocation {
	var call ompInvocation
	values := map[string]*string{
		flagModel: &call.model, "--thinking": &call.thinking, "--resume": &call.resume, "-r": &call.resume,
		flagSession: &call.resume, "--fork": &call.fork, "--session-id": &call.sessionID, "--mode": &call.mode,
		"--session-dir": &call.sessionDir, "--cwd": &call.cwd, "-e": new(string), "--extension": new(string),
	}
	var words []string
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			words = append(words, args[index+1:]...)
			break
		}
		if !strings.HasPrefix(argument, "-") {
			words = append(words, argument)
			continue
		}
		name, value, joined := strings.Cut(argument, "=")
		if target := values[name]; target != nil {
			if !joined && index+1 < len(args) {
				index++
				value = args[index]
			}
			*target = value
		}
		call.print = call.print || argument == "-p" || argument == "--print"
		call.noSession = call.noSession || argument == "--no-session"
	}
	call.prompt = strings.Join(words, " ")
	return call
}

func serveOMP(proc *process) int {
	call := parseOMPArgs(proc.args)
	if call.mode != "" && call.mode != blockText {
		warn(proc.stderr, "omp --mode %s is unpinned in this mock; it is refused, not guessed", call.mode)
		return ExitUnpinned
	}
	if call.noSession {
		warn(proc.stderr, "omp --no-session is unpinned in this mock; it is refused, not guessed")
		return ExitUnpinned
	}
	if call.cwd != "" {
		cwd, err := filepath.Abs(call.cwd)
		if err == nil {
			_, err = os.ReadDir(cwd)
		}
		if err != nil {
			warn(proc.stderr, "open omp cwd %q: %v", call.cwd, err)
			return ExitUsage
		}
		proc.cwd = cwd
	}
	session, resumed, err := newOMPSession(proc, call)
	if err != nil {
		warn(proc.stderr, "%v", err)
		return ExitUsage
	}
	if !call.print {
		if shapes := proc.script.Pane; shapes.Composer == "" || shapes.Compacted == "" {
			warn(proc.stderr, "omp pane shapes are unpinned but for the busy row; supply pane.compacted and "+
				"pane.composer in the scenario (have compacted=%q composer=%q)", shapes.Compacted, shapes.Composer)
			return ExitUnpinned
		}
		return runPane(proc, session, call.prompt, resumed)
	}
	if call.prompt == "" {
		warn(proc.stderr, "omp -p needs a prompt")
		return ExitUsage
	}
	return session.printTurn()
}

// printTurn is `omp -p`: one turn, its reply on stdout, exit.
func (session *ompSession) printTurn() int {
	proc := session.proc
	if err := session.recordUser(session.call.prompt); err != nil {
		warn(proc.stderr, "%v", err)
		return ExitUsage
	}
	for {
		step := proc.script.next()
		var err error
		switch step.Type {
		case StepToolCall:
			_, err = session.tool(step)
		case StepCompact:
			err = session.compact(step)
		case StepTurn:
			reply, busyMS, usage := proc.script.turnReply(step)
			if !proc.wait(proc.ctx, time.Duration(busyMS)*time.Millisecond) {
				err = errors.New("cancelled")
			} else if err = session.recordAssistant(reply, usage); err == nil {
				_, err = fmt.Fprintln(proc.stdout, reply)
			}
			if err = errors.Join(err, session.finish("other")); err == nil {
				return 0
			}
		case StepCrash, StepExit:
			return step.ExitCode
		default:
			warn(proc.stderr, "omp -p plays no %s step", step.Type)
			return ExitUnpinned
		}
		if err != nil {
			warn(proc.stderr, "%v", err)
			return ExitUsage
		}
	}
}
