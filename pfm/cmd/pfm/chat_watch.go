package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// runHeadlessWatch is `pfm chat watch`: the flags are pfm's, the watching is crosschat's.
func runHeadlessWatch(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	usage := "usage: pfm chat watch <target|glob>... [--transitions [--no-working] [--quiet-after SECS]] " +
		"[--idle-after SECS] [--on-idle CMD] [--on-exit CMD] [--once] [--poll SECS]"
	flags := cli.NewFlagSet("chat watch", usage, stderr)
	// The flags' own lines follow the usage line, so --help states the poll
	// default and floor a caller sizes its wait by.
	flags.Usage = func() {
		fmt.Fprintln(stderr, usage)
		flags.PrintDefaults()
	}
	transitions := flags.Bool("transitions", false, "announce every state change, after one SEEN snapshot per target")
	noWorking := flags.Bool(
		"no-working",
		false,
		"with --transitions: omit WORKING lines and include the last answer on idle lines",
	)
	quietAfter := flags.Int("quiet-after", 0, "with --transitions: seconds of unchanged transcript before QUIET")
	idleAfter := flags.Int("idle-after", 0, "seconds of idle before IDLE is emitted")
	onIdle := flags.String("on-idle", "", "shell command to run on IDLE")
	onExit := flags.String("on-exit", "", "shell command to run on EXIT or DEAD")
	once := flags.Bool("once", false, "stop each target after its first IDLE")
	minPoll := int(headless.MinPoll / time.Second)
	poll := flags.Int("poll", minPoll, fmt.Sprintf("seconds between samples (minimum %d; a smaller value runs as %d)",
		minPoll, minPoll))
	targets, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	switch {
	case len(targets) == 0:
		fmt.Fprintln(stderr, "pfm chat watch: supply at least one target or glob")
		flags.Usage()
		return 2
	case *idleAfter < 0 || *quietAfter < 0:
		fmt.Fprintln(stderr, "pfm chat watch: --idle-after and --quiet-after must be non-negative seconds")
		return 2
	case (*quietAfter > 0 || *noWorking) && !*transitions:
		fmt.Fprintln(stderr, "pfm chat watch: --quiet-after and --no-working require --transitions")
		return 2
	}
	if *poll < minPoll {
		fmt.Fprintf(stderr, "pfm chat watch: --poll %d is below the %d-second minimum; polling every %d seconds\n",
			*poll, minPoll, minPoll)
		*poll = minPoll
	}
	for _, target := range targets {
		if _, err := headless.ClassifyTarget(target); err != nil {
			fmt.Fprintf(stderr, "pfm chat watch: %v\n", err)
			return 2
		}
	}
	code, failed, err := chatVerbs(firstRuntime(runtimes)).Watch(context.Background(), chatrouter.WatchRequest{
		Targets: targets, Transitions: *transitions, NoWorking: *noWorking, Once: *once,
		QuietAfter: *quietAfter, IdleAfter: *idleAfter, Poll: *poll, OnIdle: *onIdle, OnExit: *onExit,
	}, stdout, stderr)
	if err != nil {
		if failed == "" {
			fmt.Fprintf(stderr, "pfm chat watch: %v\n", err)
			return 1
		}
		var refusal pfmchat.Refusal
		if !errors.As(err, &refusal) || refusal.Code != pfmcall.CodeUnknown {
			fmt.Fprintln(stdout, headless.ErrorLine(failed, err))
		}
		return reportChatRefusal("watch", err, failed, stdout, stderr)
	}
	return code
}
