package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/schedule"
)

const (
	scheduleSetUsage    = "usage: pfm chat schedule set {--every <interval> | --in <delay> | --at <time>} --prompt <text> [chat]"
	scheduleLsUsage     = "usage: pfm chat schedule ls [--json]"
	scheduleRmUsage     = "usage: pfm chat schedule rm <id>"
	scheduleFireCommand = "pfm internal schedule-fire"
	// storedSchedule prefixes the id of a schedule still in pfm's table, one crosschat would not take.
	storedSchedule = "pfm:"
)

func printScheduleUsage(w io.Writer) {
	fmt.Fprintln(w, scheduleSetUsage)
	fmt.Fprintln(w, scheduleLsUsage)
	fmt.Fprintln(w, scheduleRmUsage)
	fmt.Fprintln(w, "use pfm chat schedule help set|ls|rm for command options")
	fmt.Fprintln(w, "interval, delay: weekly, <N>d, or a Go duration like 90m, minimum 1m")
	fmt.Fprintln(w, "time: HH:MM (its next occurrence), YYYY-MM-DD HH:MM, or RFC 3339, at least 1m ahead")
	fmt.Fprintln(w, "--every repeats; --in and --at fire once")
}

// runChatSchedule dispatches `pfm chat schedule set|ls|rm`.
func runChatSchedule(ctx context.Context, args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	if len(args) == 0 {
		printScheduleUsage(stderr)
		return 2
	}
	runtime := firstRuntime(runtimes)
	switch args[0] {
	case helpFlag, "-h":
		printScheduleUsage(stdout)
		return 0
	case "set":
		return runScheduleSet(ctx, args[1:], stdout, stderr, runtime)
	case "ls":
		return runScheduleLs(ctx, args[1:], stdout, stderr, runtime)
	case "rm":
		return runScheduleRm(ctx, args[1:], stdout, stderr, runtime)
	default:
		fmt.Fprintf(stderr, "pfm chat schedule: unknown command %q\n", args[0])
		printScheduleUsage(stderr)
		return 2
	}
}

// reportScheduleError is reportChatRefusal under schedule's own verb; an unknown chat prints no row.
func reportScheduleError(sub string, err error, name string, stderr io.Writer) int {
	return reportChatRefusal("schedule "+sub, err, name, io.Discard, stderr)
}

func runScheduleSet(ctx context.Context, args []string, stdout, stderr io.Writer, runtime *commandRuntime) int {
	flags := cli.NewFlagSet("schedule set", scheduleSetUsage, stderr)
	every := flags.String("every", "", "recurrence: weekly, <N>d, or a Go duration like 90m, minimum 1m")
	in := flags.String("in", "", "one-time: fire once after this delay — <N>d or a Go duration like 90m, minimum 1m")
	at := flags.String("at", "", "one-time: HH:MM, YYYY-MM-DD HH:MM or RFC 3339, at least 1m ahead")
	prompt := flags.String("prompt", "", "the text sent to the chat on every fire")
	positional, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(positional) > 1 {
		fmt.Fprintln(stderr, "pfm chat schedule set: supply at most one chat; omit it for the calling chat")
		flags.Usage()
		return 2
	}
	when, err := schedule.When{Every: *every, In: *in, At: *at}.Schedule(clock.Real.Now())
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat schedule set: %v\n", err)
		return 2
	}
	if strings.TrimSpace(*prompt) == "" {
		fmt.Fprintln(stderr, "pfm chat schedule set: --prompt must not be empty")
		flags.Usage()
		return 2
	}
	when.Prompt = *prompt
	target := ""
	if len(positional) == 1 {
		target = positional[0]
	}
	answer, err := chatVerbs(runtime).ScheduleSet(ctx, target, when)
	if err != nil {
		return reportScheduleError("set", err, target, stderr)
	}
	return printScheduleAnswer("set", false, answer, stdout, stderr)
}

func printScheduleAnswer(sub string, asJSON bool, answer chatrouter.Answer, stdout, stderr io.Writer) int {
	output, err := chatrouter.ScheduleOutput(sub, asJSON, answer)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat schedule %s: %v\n", sub, err)
		return 1
	}
	fmt.Fprint(stdout, output)
	return 0
}

func runScheduleLs(ctx context.Context, args []string, stdout, stderr io.Writer, runtime *commandRuntime) int {
	flags := cli.NewFlagSet("schedule ls", scheduleLsUsage, stderr)
	asJSON := flags.Bool("json", false, "print the schedules as a JSON array")
	positional, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(positional) != 0 {
		flags.Usage()
		return 2
	}
	rows, answer, err := chatVerbs(runtime).ScheduleList(ctx)
	if err != nil {
		return reportScheduleError("ls", err, "", stderr)
	}
	if *asJSON {
		return printScheduleAnswer("ls", true, answer, stdout, stderr)
	}
	if err := chatrouter.WriteScheduleTable(stdout, rows); err != nil {
		fmt.Fprintf(stderr, "pfm chat schedule ls: %v\n", err)
		return 1
	}
	return 0
}

func runScheduleRm(ctx context.Context, args []string, stdout, stderr io.Writer, runtime *commandRuntime) int {
	if len(args) == 1 && cli.IsHelpFlag(args[0]) {
		fmt.Fprintln(stdout, scheduleRmUsage)
		fmt.Fprintln(stdout, "Remove a schedule by the ID shown by pfm chat schedule ls.")
		return 0
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, scheduleRmUsage)
		return 2
	}
	number, stored := strings.CutPrefix(args[0], storedSchedule)
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil || id <= 0 {
		fmt.Fprintf(stderr, "pfm chat schedule rm: %q is not a schedule id\n", args[0])
		fmt.Fprintln(stderr, scheduleRmUsage)
		return 2
	}
	if err := chatVerbs(runtime).ScheduleRemove(ctx, id, stored); err != nil {
		return reportScheduleError("rm", err, args[0], stderr)
	}
	fmt.Fprintf(stdout, "removed schedule %s\n", args[0])
	return 0
}

// runScheduleFire is `pfm internal schedule-fire`, the line pfm's timer runs: it moves stored schedules
// to crosschat and has crosschat fire what is due.
func runScheduleFire(args []string, _, stderr io.Writer, runtime commandRuntime) int {
	if len(args) != 0 {
		fmt.Fprintf(stderr, "usage: %s\n", scheduleFireCommand)
		return 2
	}
	err := chatVerbs(&runtime).FireSchedules(context.Background())
	var refusal pfmchat.Refusal
	switch {
	case errors.As(err, &refusal):
		fmt.Fprintf(stderr, "%s: %s\n", scheduleFireCommand, refusal.Message)
		return refusal.Code
	case err != nil:
		fmt.Fprintf(stderr, "%s: %v\n", scheduleFireCommand, err)
		return 1
	}
	return 0
}
