package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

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
	scheduleTimeLayout  = "2006-01-02 15:04"
	schedulePromptRunes = 60
	// storedSchedule prefixes the id of a schedule still in pfm's table, one crosschat would not take.
	storedSchedule = "pfm:"
)

func printScheduleUsage(w io.Writer) {
	fmt.Fprintln(w, scheduleSetUsage)
	fmt.Fprintln(w, "       pfm chat schedule ls [--json]")
	fmt.Fprintln(w, "       pfm chat schedule rm <id>")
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
	at := flags.String("at", "", "one-time: fire once at this local time")
	prompt := flags.String("prompt", "", "the text sent to the chat on every fire")
	positional, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(positional) > 1 {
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
	if err := writeScheduleTable(stdout, rows); err != nil {
		fmt.Fprintf(stderr, "pfm chat schedule ls: %v\n", err)
		return 1
	}
	return 0
}

// scheduleMoment is a time crosschat wrote, to the minute; "-" stays.
func scheduleMoment(text string) string {
	moment, err := time.ParseInLocation(chatrouter.ScheduleTime, text, time.Local)
	if err != nil {
		if text == "" {
			return "-"
		}
		return text
	}
	return moment.Format(scheduleTimeLayout)
}

func schedulePromptColumn(prompt string) string {
	flat := strings.Join(strings.Fields(prompt), " ")
	runes := []rune(flat)
	if len(runes) <= schedulePromptRunes {
		return flat
	}
	return string(runes[:schedulePromptRunes-1]) + "…"
}

// writeScheduleTable prints the aligned table; a schedule whose last fire
// failed carries one indented line saying so beneath its row.
func writeScheduleTable(out io.Writer, rows []chatrouter.ScheduleRow) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(out, "no schedules")
		return err
	}
	var table strings.Builder
	writer := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	fmt.Fprintln(writer, "ID\tCHAT\tEVERY\tNEXT\tLAST\tUNSEEN\tPROMPT")
	for index := range rows {
		row := &rows[index]
		every := row.Every
		if every == "" {
			every = "once"
		}
		fmt.Fprintf(writer, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", row.ID, row.To, every,
			scheduleMoment(row.Next), scheduleMoment(row.LastAt), row.Unseen, schedulePromptColumn(row.Body))
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("render schedule table: %w", err)
	}
	lines := strings.Split(strings.TrimRight(table.String(), "\n"), "\n")
	var rendered strings.Builder
	rendered.WriteString(lines[0] + "\n")
	for index := range rows {
		rendered.WriteString(lines[index+1] + "\n")
		if row := &rows[index]; row.LastError != "" {
			fmt.Fprintf(&rendered, "  last fire failed %s: %s\n", scheduleMoment(row.LastAt), row.LastError)
		}
	}
	if _, err := io.WriteString(out, rendered.String()); err != nil {
		return fmt.Errorf("write schedule table: %w", err)
	}
	return nil
}

func runScheduleRm(ctx context.Context, args []string, stdout, stderr io.Writer, runtime *commandRuntime) int {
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
