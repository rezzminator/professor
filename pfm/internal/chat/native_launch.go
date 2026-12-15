package chat

// The run a dead native seat relaunches with, shared by the restore of a seat
// into its restored Herdr pane and the revival of a seat as a new tab.

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/reload"
)

// nativeLaunch is the run a dead native seat relaunches with: its resume, or,
// for a chat opened and never prompted, a fresh start (fresh true). A seat's
// session id is provisional until its engine names a conversation: Claude Code
// writes no transcript before the first turn, and Codex and OpenCode report the
// real id only then, so a resume of such a chat ends on "No conversation found".
// Claude restarts under its own session id; Codex and OpenCode have no way to
// pick one and start a new session.
func nativeLaunch(
	ctx context.Context,
	runtime config.Runtime,
	run fleetdb.SeatRun,
	seat fleetdb.Seat,
	stderr io.Writer,
) (fleetdb.SeatRun, bool, error) {
	run, err := resumeNativeRun(run, seat, runtime.Config, stderr)
	engineID := pfmengine.ID(seat.Engine)
	if err != nil || !NeverPrompted(ctx, runtime, engineID, seat.SessionID, run.Env, stderr) {
		return run, false, err
	}
	var resume, fresh []string
	switch engineID {
	case pfmengine.Codex:
		if resume, err = action.CodexArgs("", "", "", nil, action.CodexResume, seat.SessionID); err != nil {
			return run, false, err
		}
	case pfmengine.OpenCode:
		resume, fresh = []string{"--session", seat.SessionID, run.CWD}, []string{run.CWD}
	default:
		resume = claudelaunch.SessionArgs("", seat.SessionID, false)
		fresh = claudelaunch.SessionArgs(seat.SessionID, "", false)
	}
	if !slices.Equal(run.Args[max(len(run.Args)-len(resume), 0):], resume) {
		return run, false, fmt.Errorf("chat %s: resume recipe does not end on its resume: %q", seat.SessionID, run.Args)
	}
	run.Args = append(run.Args[:len(run.Args)-len(resume)], fresh...)
	fmt.Fprintf(stderr, "pfm chat open: chat %s was never prompted; starting it fresh\n", seat.SessionID)
	return run, true, nil
}

// resumeNativeRun retains the structured launch's preferences except policies
// refreshed at execution. Birth identity and its initial prompt are never resent.
func resumeNativeRun(
	run fleetdb.SeatRun,
	seat fleetdb.Seat,
	machine config.Config,
	stderr io.Writer,
) (fleetdb.SeatRun, error) {
	engineID := pfmengine.ID(seat.Engine)
	if _, err := pfmengine.Lookup(engineID); err != nil {
		return run, err
	}
	if seat.SessionID == "" {
		return reload.RefreshRecipeRemoteControl(run, engineID, machine, seat.Name, stderr), nil
	}
	recorded := run.Args
	if engineID == pfmengine.Claude {
		parsed, err := claudelaunch.Parse(append([]string{run.Binary}, run.Args...))
		for _, warning := range parsed.Warnings {
			fmt.Fprintf(stderr, "pfm WARN: chat %q: restored recipe %s\n", seat.Name, warning)
		}
		if err != nil {
			fmt.Fprintf(
				stderr,
				"pfm WARN: chat %q: restored recipe unparsable (%v); resuming with default launch args\n",
				seat.Name,
				err,
			)
			recorded = nil
		}
	}
	remove := make(map[string]bool)
	arity := map[string]bool{claudelaunch.SettingsFlag: true}
	for _, knob := range claudelaunch.Knobs {
		if knob.Wire == claudelaunch.WireFlag {
			for _, flag := range strings.Split(knob.Target, "|") {
				if strings.HasPrefix(flag, "-") {
					arity[flag] = knob.Name != "permissionMode" && knob.Name != restoredKnobFork
				}
			}
		}
		switch knob.Name {
		case "sessionID", "resume", restoredKnobName, restoredKnobFork:
			remove[knob.Target] = knob.Name != restoredKnobFork
		}
	}
	arity[claudelaunch.PermissionModeFlag] = true // the one permissionMode flag that takes a value
	if engineID != pfmengine.Claude {
		remove = map[string]bool{"--prompt": true, "--session": true, "--continue": false}
	}
	// Raw engines have no flag registry; match the canonical recipe producers.
	switch engineID {
	case pfmengine.Codex:
		arity = map[string]bool{
			pfmengine.CodexNoDaemon:                      false,
			"--dangerously-bypass-approvals-and-sandbox": false,
			"--full-auto":                                false,
			"--sandbox":                                  true,
			"--model":                                    true,
			"-c":                                         true,
		}
	case pfmengine.OpenCode:
		arity = map[string]bool{"--model": true}
	}
	args := make([]string, 0, len(recorded)+2)
	for i := 0; i < len(recorded); i++ {
		word := recorded[i]
		key, _, inline := strings.Cut(word, "=")
		if takesValue, ok := remove[key]; ok {
			// A removed flag missing its value has nothing more to strip.
			if takesValue && !inline && i+1 < len(recorded) && !strings.HasPrefix(recorded[i+1], "-") {
				i++
			}
			continue
		}
		if word == "--" {
			break
		}
		if !strings.HasPrefix(word, "-") {
			continue
		}
		if !inline && i+1 < len(recorded) && !strings.HasPrefix(recorded[i+1], "-") {
			takesValue, known := arity[key]
			if !known {
				// The next word may be its value or the birth prompt: drop both, never resend a prompt.
				fmt.Fprintf(
					stderr,
					"pfm WARN: chat %q: restored recipe flag %s has an ambiguous value; dropped\n",
					seat.Name,
					key,
				)
				i++
				continue
			}
			args = append(args, word)
			if takesValue {
				i++
				args = append(args, recorded[i])
			}
			continue
		}
		args = append(args, word)
	}
	switch engineID {
	case pfmengine.Claude:
		// A pin that cannot be refreshed costs only the theme: the chat resumes as recorded.
		if refreshed, err := claudelaunch.RefreshThemePin(args); err != nil {
			fmt.Fprintf(
				stderr,
				"pfm WARN: chat %q: restored theme pin not refreshed (%v); resuming with the recorded settings\n",
				seat.Name,
				err,
			)
		} else {
			args = refreshed
		}
		args = append(args, claudelaunch.SessionArgs("", seat.SessionID, false)...)
	case pfmengine.Codex:
		tail, err := action.CodexArgs("", "", "", nil, action.CodexResume, seat.SessionID)
		if err != nil {
			return run, err
		}
		args = append(args, tail...)
	case pfmengine.OpenCode:
		args = append(args, "--session", seat.SessionID, run.CWD)
	}
	run.Args = args
	run.Env = herdr.StripReporter(run.Env)
	return reload.RefreshRecipeRemoteControl(run, engineID, machine, seat.Name, stderr), nil
}
