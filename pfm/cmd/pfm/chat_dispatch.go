package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/hostcheck"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// commandRunner starts every child the commands run: the real runner, observed;
// a test overrides this var to script them.
var commandRunner deps.Runner = obs.Runner(deps.RealRunner{})

// Headless exit codes are a scripting contract: 0 means the verb succeeded.
const (
	helpFlag        = "--help"
	helpCommand     = "help"
	askAction       = "ask"
	jsonFormat      = "json"
	newAction       = "new"
	thenAction      = "then"
	codeUnknownChat = 4
	codeDeadChat    = 3
	// codeAwaitTimeout means delivered but still working; callers may retry.
	codeAwaitTimeout = 5
	// codeUndelivered means nothing reached the model.
	codeUndelivered = 6
	// codeAwaitSuperseded says the chat answered, but a second message reached
	// it mid-wait — the printed answer is the newest one and may be theirs.
	// The answer is real and is printed; the claim on it is not provable, so
	// it is not a 0.
	codeAwaitSuperseded = 7
	// codeTurnError says the prompt was delivered and the model server
	// refused it: the turn ended on an API error, not an answer.
	codeTurnError = 8
)

func runHeadless(
	args []string,
	stdout, stderr io.Writer,
	runtime commandRuntime,
) int {
	if len(args) == 0 || args[0] == helpCommand || args[0] == helpFlag || args[0] == "-h" {
		return runHeadlessExec([]string{helpFlag}, os.Stdin, stdout, stderr, runtime)
	}
	if args[0] == "exec" {
		return runHeadlessExec(args[1:], os.Stdin, stdout, stderr, runtime)
	}
	if strings.HasPrefix(args[0], "-") {
		return runHeadlessExec(args, os.Stdin, stdout, stderr, runtime)
	}
	if len(args) > 0 {
		switch args[0] {
		case "run":
			args[0] = newAction
		case transcriptCommand:
			args[0] = "read"
		}
	}
	return runChatWithRuntime(args, os.Stdin, stdout, stderr, runtime, context.Background())
}

func runChatWithRuntime(
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	runtime commandRuntime,
	ctx context.Context,
) int {
	if len(args) == 0 {
		printChatUsage(stderr)
		return 2
	}
	verb, rest := args[0], args[1:]
	code, handled, rest := runChatVerbAcrossLink(ctx, verb, rest, stdout, stderr, runtime)
	if handled {
		return code
	}
	switch verb {
	case newAction:
		return runRun(ctx, rest, stdout, stderr, runtime, paths.OSEnv{}, clock.Real)
	case "open":
		return runChatOpen(rest, stdout, stderr, runtime)
	case "read":
		return runChatRead(rest, stdin, stdout, stderr, runtime)
	case "last":
		return runHeadlessLast(rest, stdout, stderr, runtime)
	case "status":
		return runHeadlessStatus(rest, stdout, stderr, runtime)
	case "stream":
		return runHeadlessStream(rest, stdout, stderr, runtime)
	case "call":
		return runHeadlessCall(ctx, rest, stdout, stderr, runtime)
	case askAction:
		return runHeadlessAsk(ctx, rest, stdout, stderr, runtime)
	case "watch":
		return runHeadlessWatch(rest, stdout, stderr, runtime)
	case "capture":
		return runChatCapture(rest, stdout, stderr, runtime)
	case "keys":
		return runChatKeys(rest, stdout, stderr, runtime)
	case "recover":
		return runChatRecover(rest, stdout, stderr, runtime)
	case "name":
		return runChatNameContext(ctx, rest, stdout, stderr, runtime)
	case "kill":
		return runChatKillContext(ctx, rest, stdout, stderr, runtime)
	case "switch":
		return runChatSwitch(ctx, rest, stdout, stderr, runtime)
	case "unkill":
		return runChatUnkillContext(ctx, rest, stdout, stderr, runtime)
	case "end":
		return runChatEnd(rest, stdout, stderr, runtime)
	case "schedule":
		return runChatSchedule(ctx, rest, stdout, stderr, runtime)
	case "reload":
		return runChatReload(ctx, rest, stdout, stderr, runtime)
	case "space":
		return runChatSpace(ctx, rest, stdout, stderr, runtime)
	case whoamiCommand:
		// Compatibility alias for the public `pfm whoami` command.
		return runWhoami(rest, stdout, stderr, runtime)
	case "save":
		return runChatSaveContext(ctx, rest, stdout, stderr, runtime)
	case "find", branchAction, "history", "ls", link.VerbComms:
		if verb == "ls" && len(rest) == 1 && rest[0] == "--reap" {
			return hostcheck.RunTmuxReap(&runtime, stdout, stderr)
		}
		return runChatSatellite(verb, rest, stdin, stdout, stderr, paths.OSEnv{}, clock.Real, runtime)
	case "modal":
		return runChatModal(rest, stdout, stderr, runtime)
	case "resolve":
		return runChatResolve(rest, stdout, stderr, runtime)
	case helpCommand, "-h", helpFlag:
		printChatUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "pfm chat: unknown command %q\n", verb)
		printChatUsage(stderr)
		return 2
	}
}

func printChatUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: pfm chat <command> [options]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	fmt.Fprintln(w, "  new         start a named chat on its own server")
	fmt.Fprintln(w, "  open        open a chat by name, socket, or id")
	fmt.Fprintln(w, "  switch      show a chat to the person and keep this one running")
	fmt.Fprintln(w, "  status      inspect state; --summary recaps the last exchange, --ask reads the live pane")
	fmt.Fprintln(w, "  last        the chat's last assistant message")
	fmt.Fprintln(w, "  read        read the chat's transcript")
	fmt.Fprintln(w, "  stream      follow the transcript as it is written")
	fmt.Fprintln(w, "  call        deliver a message to the chat")
	fmt.Fprintln(w, "  ask         deliver a message and wait for the answer")
	fmt.Fprintln(w, "  watch       block, reporting IDLE / EXIT / DEAD")
	fmt.Fprintln(w, "  capture     print a live chat's tmux scrollback")
	fmt.Fprintln(w, "  keys        press keys in a live chat's pane (Escape, Enter, C-c, …)")
	fmt.Fprintln(w, "  recover     rebuild a Codex conversation from its rollout")
	fmt.Fprintln(w, "  name        rename a chat and converge its window")
	fmt.Fprintln(w, "  kill        kill a chat, optionally closing it")
	fmt.Fprintln(w, "  unkill      remove a chat kill")
	fmt.Fprintln(w, "  end         end a chat's tmux server")
	fmt.Fprintln(w, "  schedule    recurring alarms that wake a chat: set | ls | rm")
	fmt.Fprintln(w, "  reload      restart a chat in place under another account, model, effort or cache mode")
	fmt.Fprintln(w, "  space       move this chat into a named Herdr space; no name returns it to its folder's place")
	fmt.Fprintln(w, "  find/save/branch/history/ls/comms/resolve")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "targets: seat:<id> is an exact durable native seat, never a label or pane fallback")
	fmt.Fprintln(w, "labels: the prefix seat: is reserved (case-insensitive)")
	fmt.Fprintln(w, "exit codes: 0 done · 2 usage · 3 chat dead · 4 no such chat")
	fmt.Fprintln(w, "            5 answer timed out · 6 message not delivered / blocked at folder-trust")
}

// reportTargetError renders a verb's target failure on the CLI contract: an
// unknown chat prints its missing row and exits codeUnknownChat; a scan that
// could not look exits 2 and never reads as "no such chat".
func reportTargetError(err error, name string, stdout, stderr io.Writer, asJSON bool) int {
	if errors.Is(err, pfmchat.ErrUnknownChat) {
		return renderNoSuchChat(name, stdout, stderr, asJSON)
	}
	failure := pfmchat.TargetFailure(err, name)
	fmt.Fprintf(stderr, "pfm chat: %s\n", failure.Message)
	return failure.Code
}

func runHeadlessStatus(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(
		"chat status",
		"usage: pfm chat status <target> [--json] [--summary] [--ask] [--engine claude|codex] [--model MODEL]",
		stderr,
	)
	asJSON := flags.Bool(jsonFormat, false, "emit one JSON object")
	withSummary := flags.Bool("summary", false, "summarize the last exchange")
	withAsk := flags.Bool(
		askAction,
		false,
		"answer the chat's current status from its live pane capture and last exchange",
	)
	summaryEngine := flags.String("engine", "", "override the configured ask engine")
	summaryModel := flags.String("model", "", "override the configured ask model")
	names, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(names) != 1 {
		flags.Usage()
		return 2
	}
	if !*withSummary && !*withAsk && (*summaryEngine != "" || *summaryModel != "") {
		fmt.Fprintln(stderr, "pfm chat status: --engine and --model require --summary or --ask")
		return 2
	}
	var summaryEngineID pfmengine.ID
	if *summaryEngine != "" {
		var parseErr error
		summaryEngineID, parseErr = pfmengine.Parse(*summaryEngine)
		if parseErr != nil {
			fmt.Fprintf(stderr, "pfm chat status: %v\n", parseErr)
			return 1
		}
	}
	status, err := chatVerbs(firstRuntime(runtimes)).Status(context.Background(), pfmchat.StatusRequest{
		Target: names[0], Summary: *withSummary, Ask: *withAsk,
		Engine: summaryEngineID, Model: *summaryModel,
	})
	var refusal pfmchat.Refusal
	if errors.As(err, &refusal) && refusal.Code == pfmcall.CodeUnknown {
		return renderNoSuchChat(names[0], stdout, stderr, *asJSON)
	}
	if err != nil {
		return reportChatRefusal("status", err, names[0], stdout, stderr)
	}
	if *asJSON {
		if err := writeJSON(stdout, status); err != nil {
			fmt.Fprintf(stderr, "pfm chat status: encode JSON: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprintln(stdout, status.Line())
		if *withSummary {
			fmt.Fprintln(stdout, status.SummaryLine())
		}
		if *withAsk {
			fmt.Fprintln(stdout, status.AskLine())
		}
	}
	return pfmchat.StatusCode(status)
}

func runHeadlessTranscript(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(
		"chat read",
		"usage: pfm chat read <target> [--tail N] [--condensed] [--json]",
		stderr,
	)
	tail := flags.Int("tail", 1, "how many entries to read, newest last")
	condensed := flags.Bool("condensed", false, "one T/A/U line per entry")
	asJSON := flags.Bool(jsonFormat, false, "emit a JSON array of entries")
	names, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(names) != 1 || *tail < 1 {
		flags.Usage()
		return 2
	}
	ctx := context.Background()
	chat, entries, truncated, err := chatVerbs(firstRuntime(runtimes)).Read(ctx, names[0], *tail)
	if err != nil {
		var unknown pfmchat.Refusal
		if errors.As(err, &unknown) && unknown.Code == pfmcall.CodeUnknown {
			return renderNoSuchChat(names[0], stdout, stderr, *asJSON)
		}
		refusal := pfmchat.LastRefusal(err, pfmchat.LastResult{Chat: chat}, names[0])
		return reportChatRefusal("read", refusal, names[0], stdout, stderr)
	}
	switch {
	case *asJSON:
		if err := writeJSON(stdout, map[string]any{
			"name":      chat.Name,
			"engine":    chat.Engine,
			"path":      chat.Path,
			"truncated": truncated,
			"entries":   entries,
		}); err != nil {
			fmt.Fprintf(stderr, "pfm chat read: encode JSON: %v\n", err)
			return 1
		}
	case *condensed:
		for _, entry := range entries {
			fmt.Fprintln(stdout, transcript.Condensed(entry))
		}
	default:
		for _, entry := range entries {
			fmt.Fprintf(stdout, "%s: %s\n", entry.Role, entryText(entry))
		}
	}
	return 0
}

func runHeadlessLast(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat last", "usage: pfm chat last <target>", stderr)
	names, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(names) != 1 {
		flags.Usage()
		return 2
	}
	result, err := chatVerbs(firstRuntime(runtimes)).Last(context.Background(), pfmchat.LastRequest{Target: names[0]})
	if err != nil {
		return reportChatRefusal("last", pfmchat.LastRefusal(err, result, names[0]), names[0], stdout, stderr)
	}
	fmt.Fprintln(stdout, result.Text)
	return 0
}

func runHeadlessStream(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(
		"chat stream",
		"usage: pfm chat stream <target> [--filter REGEX] [--margin N] "+
			"[--from-start] [--raw] [--no-follow]",
		stderr,
	)
	filter := flags.String("filter", "", "keep only lines matching this regexp")
	margin := flags.Int("margin", 0, "lines of context on each side of a match")
	fromStart := flags.Bool("from-start", false, "replay the transcript before following")
	raw := flags.Bool("raw", false, "print full entry text instead of condensed lines")
	noFollow := flags.Bool("no-follow", false, "drain what exists and exit")
	names, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(names) != 1 || *margin < 0 {
		flags.Usage()
		return 2
	}
	if *filter != "" {
		if _, err := regexp.Compile(*filter); err != nil {
			fmt.Fprintf(stderr, "pfm chat stream: bad --filter: %v\n", err)
			return 2
		}
	}
	code, err := chatVerbs(firstRuntime(runtimes)).Stream(context.Background(), chatrouter.StreamRequest{
		Target: names[0], Filter: *filter, Margin: *margin,
		FromStart: *fromStart, Raw: *raw, Follow: !*noFollow,
	}, stdout, stderr)
	if err != nil {
		return reportChatRefusal("stream", err, names[0], stdout, stderr)
	}
	return code
}

func runHeadlessCall(ctx context.Context, args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(
		"chat call",
		"usage: pfm chat call [--force-now] [--then STEER]... [--file PATH] [--allow-unsigned] <target> <message>\n"+
			"       pfm chat call [flags] --to TARGET[,TARGET...] [--to TARGET]... <message>\n"+
			"       several targets are a broadcast: delivered in parallel, one report per target,\n"+
			"       exit 0 only when every target took it\n"+
			"       `/compact` is refused here — pfm never types a compaction",
		stderr,
	)
	var force, allowUnsigned bool
	flags.BoolVar(&force, "now", false, "interrupt a working chat instead of waiting")
	flags.BoolVar(&force, "force-now", false, "interrupt a working chat instead of waiting")
	flags.BoolVar(&allowUnsigned, "allow-unsigned", false, "send even when no sender identity can be derived")
	messageFile := flags.String("file", "", "read the message from a file")
	var steers cli.StringList
	flags.Var(&steers, thenAction, "follow-up steer; repeat for a chain")
	var targets []string
	toGiven := false
	flags.Func("to", "target chat; repeat or comma-separate for a broadcast", func(value string) error {
		toGiven = true
		names := link.LocalTargets(runtimeLinks(firstRuntime(runtimes)), strings.Split(value, ","))
		targets = appendCallTargets(targets, names)
		return nil
	})
	// Parse only flags before the name; the message may start with a dash.
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	filePath := *messageFile
	// Every refusal names its reason: a bare usage text sent a 42-chat
	// broadcast loop guessing at which argument it had wrong.
	refuse := func(reason string) int {
		fmt.Fprintf(stderr, "pfm chat call: %s\n", reason)
		flags.Usage()
		return 2
	}
	body := flags.Args()
	if !toGiven {
		if len(body) >= 2 && body[1] == "--file" {
			if filePath != "" {
				return refuse("--file given twice")
			}
			if len(body) < 3 {
				return refuse("--file needs a path")
			}
			filePath = body[2]
			body = append([]string{body[0]}, body[3:]...)
		}
		if len(body) == 0 {
			return refuse("no target chat given")
		}
		targets, body = body[:1], body[1:]
	}
	if len(targets) == 0 {
		return refuse("no target chat given")
	}
	if filePath != "" {
		// A blank message beside --file is how a loop passes "no inline
		// body"; only a real one conflicts with the file.
		if strings.TrimSpace(strings.Join(body, "")) != "" {
			return refuse("--file and a message argument both given; pass one")
		}
		body = nil
	}
	if filePath == "" && len(body) == 0 {
		return refuse("no message given; pass <message> or --file PATH")
	}
	message := strings.Join(body, " ")
	if filePath != "" {
		content, err := os.ReadFile(filePath)
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat call: read --file: %v\n", err)
			return 2
		}
		message = string(content)
	}
	if strings.TrimSpace(message) == "" {
		fmt.Fprintln(stderr, "pfm chat call: refusing to call an empty message")
		return 2
	}
	call := headlessCall{
		ctx:     ctx,
		message: message, force: force, allowUnsigned: allowUnsigned,
		steers: steers,
	}
	if len(targets) == 1 {
		return callOneHeadless(call, targets[0], stdout, stderr, runtimes...)
	}
	return broadcastHeadlessCall(targets, func(target string, out, errOut io.Writer) int {
		return callOneHeadless(call, target, out, errOut, runtimes...)
	}, stdout, stderr)
}

// appendCallTargets adds each named target once, trimmed, skipping blanks: a
// target listed twice would receive the message twice.
func appendCallTargets(targets, names []string) []string {
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" && !slices.Contains(targets, name) {
			targets = append(targets, name)
		}
	}
	return targets
}

// broadcastHeadlessCall delivers to every target at once — a busy target
// waits for idle on its own, never holding up the rest — then prints each
// target's report in the order given and a delivered N/M summary.
func broadcastHeadlessCall(
	targets []string,
	deliver func(target string, stdout, stderr io.Writer) int,
	stdout, stderr io.Writer,
) int {
	type report struct {
		out, err bytes.Buffer
		code     int
	}
	reports := make([]report, len(targets))
	var wait sync.WaitGroup
	for index, target := range targets {
		wait.Go(func() {
			reports[index].code = deliver(target, &reports[index].out, &reports[index].err)
		})
	}
	wait.Wait()
	var failed []string
	for index, target := range targets {
		current := &reports[index]
		if current.code == 0 {
			fmt.Fprintf(stdout, "=== %s: delivered\n", target)
		} else {
			failed = append(failed, target)
			fmt.Fprintf(stderr, "=== %s: FAILED (exit %d)\n", target, current.code)
		}
		_, _ = stdout.Write(current.out.Bytes())
		_, _ = stderr.Write(current.err.Bytes())
	}
	delivered := len(targets) - len(failed)
	if len(failed) == 0 {
		fmt.Fprintf(stdout, "pfm chat call: broadcast delivered %d/%d\n", delivered, len(targets))
		return 0
	}
	fmt.Fprintf(
		stderr,
		"pfm chat call: broadcast delivered %d/%d; not delivered: %s\n",
		delivered, len(targets), strings.Join(failed, ", "),
	)
	return codeUndelivered
}

// headlessCall is one parsed `pfm chat call`, sent to each of its targets.
type headlessCall struct {
	ctx                  context.Context // carries the link origin of a message sent from another machine
	message              string
	force, allowUnsigned bool
	steers               []string
}

func callOneHeadless(call headlessCall, targetName string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	verbs := chatVerbs(firstRuntime(runtimes))
	request := pfmcall.Request{
		Target: targetName, Message: call.message, ForceNow: call.force, Then: call.steers,
	}
	sender := messageSender(call.ctx, runtimes)
	sender.AllowUnsigned = call.allowUnsigned
	result, err := verbs.Call(call.ctx, request, sender)
	var refusal pfmchat.Refusal
	if errors.As(err, &refusal) && refusal.Code == pfmcall.CodeUnknown {
		// A transcript's path or an excerpt of it names its session too.
		session, found, lookErr := sessionNamedByTranscript(targetName, runtimes...)
		if lookErr != nil {
			fmt.Fprintf(stderr, "pfm chat call: %v\n", lookErr)
			return codeUnknownChat
		}
		if found {
			request.Target = session
			result, err = verbs.Call(call.ctx, request, sender)
		}
	}
	if errors.As(err, &refusal) {
		result, err = pfmcall.Result{Code: refusal.Code, Message: refusal.Message}, nil
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat call: %v\n", err)
		return codeUndelivered
	}
	return writeCallResult(result, targetName, stdout, stderr)
}

func writeCallResult(result pfmcall.Result, target string, stdout, stderr io.Writer) int {
	if result.Unsigned {
		// Only the sender can act on it.
		writeUnsignedCallWarning(stderr)
	}
	switch result.Code {
	case 0:
		fmt.Fprintln(stdout, result.Message)
		return 0
	case pfmcall.CodeUnknown:
		return renderNoSuchChat(target, io.Discard, stderr, false)
	}
	fmt.Fprintln(stderr, result.Message)
	if result.Code == pfmcall.CodeAmbiguous || result.Code == pfmcall.CodeDead {
		return result.Code
	}
	return codeUndelivered
}

// writeUnsignedCallWarning explains the risk of an explicit unsigned send.
func writeUnsignedCallWarning(stderr io.Writer) {
	fmt.Fprintln(
		stderr,
		"WARNING: sent UNSIGNED (--allow-unsigned) — this process derived no"+
			" identity of its own, so the recipient cannot verify who sent"+
			" this and should not act on it. If this ran DETACHED"+
			" (setsid/nohup/disowned), that is why: detaching severs the"+
			" process chain the handle is recovered from. Send from the chat"+
			" itself, or state it: "+
			pfmcall.SenderSessionEnv+"=$(pfm whoami) "+
			pfmcall.SenderLabelEnv+"=<label> <command>.",
	)
}

func entryText(entry transcript.Entry) string {
	if entry.Role == transcript.RoleTool {
		return entry.Tool + " " + entry.Input
	}
	return entry.Text
}
