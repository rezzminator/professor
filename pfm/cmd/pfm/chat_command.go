package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/action"
	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/naming"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

func renderNoSuchChat(name string, stdout, stderr io.Writer, asJSON bool) int {
	if asJSON {
		if err := writeJSON(stdout, headless.Missing(name)); err != nil {
			fmt.Fprintf(stderr, "pfm chat: encode JSON: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(stdout, "%s\t%s\n", name, headless.StateMissing)
	}
	fmt.Fprintf(stderr, "pfm chat: %s\n", pfmcall.UnknownChat(name).Message)
	return codeUnknownChat
}

func writeJSON(out io.Writer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func runChatRead(args []string, _ io.Reader, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	if readsExcerpt(args) {
		return runChatReadExcerpt(args, stdout, stderr, runtimes...)
	}
	return runHeadlessTranscript(args, stdout, stderr, runtimes...)
}

// readsExcerpt is `chat read`'s test for its excerpt-file form: a regular file, never a .jsonl
// transcript, as the first argument. A target with options always names a
// chat, even if a file in the current directory happens to share its name.
func readsExcerpt(args []string) bool {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || len(args) > 1 && strings.HasPrefix(args[1], "-") {
		return false
	}
	info, err := os.Stat(args[0])
	return err == nil && info.Mode().IsRegular() && filepath.Ext(args[0]) != ".jsonl"
}

func runChatOpen(
	args []string,
	stdout, stderr io.Writer,
	runtime commandRuntime,
) (exitCode int) {
	flags := cli.NewFlagSet("chat open", "usage: pfm chat open [--restored] <target>", stderr)
	restored := flags.Bool("restored", false, "resume a restored pane without interactive prompts")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	if *restored { // a restored pane's own id on this machine, never a {link}:{chat} target
		return pfmchat.OpenRestoredID(
			context.Background(), flags.Arg(0), chatVerbs(&runtime).RestoredStart(), stdout, stderr, &runtime,
		)
	}
	code, handled, target := openAcrossLink(flags.Arg(0), stdout, stderr, runtime)
	if handled {
		return code
	}
	opened, err := chatVerbs(&runtime).Open(context.Background(), "picker", target)
	launchnotice.Print(stderr, "pfm chat open", opened.Warnings)
	if err == nil {
		launchnotice.Pause(stderr, "pfm chat open", opened.Warnings) // what shows next covers them
		err = showOpened(stdout, opened, runtime.Paths)
	}
	return openFailure("open", err, target, stdout, stderr)
}

// openFailure prints why a chat did not open and is the verb's exit code, 0 for no failure.
func openFailure(verb string, err error, target string, stdout, stderr io.Writer) int {
	var refusal pfmchat.Refusal
	switch {
	case err == nil:
		return 0
	case errors.As(err, &refusal) && refusal.Code == codeUnknownChat:
		return renderNoSuchChat(target, stdout, stderr, false)
	case errors.As(err, &refusal):
		fmt.Fprintf(stderr, "pfm chat %s: %s\n", verb, refusal.Message)
		return refusal.Code
	}
	fmt.Fprintf(stderr, "pfm chat %s: %v\n", verb, err)
	return spawn.FailureCode(err)
}

// showOpened hands this terminal to an opened chat. A chat already brought in front needs nothing.
func showOpened(stdout io.Writer, opened chatrouter.Opened, values paths.Values) error {
	line := opened.Line(values)
	if line == "" {
		return nil
	}
	return action.Dispatch(stdout, line)
}

func runChatKill(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) (code int) {
	return runChatKillContext(context.Background(), args, stdout, stderr, runtimes...)
}

func runChatKillContext(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
	runtimes ...commandRuntime,
) (code int) {
	flags := cli.NewFlagSet("chat kill", "usage: pfm chat kill <target> [--exit]", stderr)
	flags.Bool("exit", false, "accepted for compatibility; kill already hides and stops the chat")
	targets, code, ok := cli.ParseFlagsAnywhere(flags, args)
	if !ok {
		return code
	}
	if len(targets) != 1 {
		flags.Usage()
		return 2
	}
	defer func() { pfmchat.RecordVerb(ctx, "kill", code) }()
	line, err := chatVerbs(firstRuntime(runtimes)).Kill(ctx, targets[0])
	if err != nil {
		return reportChatRefusal("kill", err, targets[0], stdout, stderr)
	}
	fmt.Fprintln(stdout, line)
	return 0
}

func runChatUnkill(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) (code int) {
	return runChatUnkillContext(context.Background(), args, stdout, stderr, runtimes...)
}

func runChatUnkillContext(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
	runtimes ...commandRuntime,
) (code int) {
	flags := cli.NewFlagSet("chat unkill", "usage: pfm chat unkill <target>", stderr)
	if parseCode, ok := cli.ParseFlags(flags, args); !ok {
		return parseCode
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	defer func() { pfmchat.RecordVerb(ctx, "unkill", code) }()
	id, err := chatVerbs(firstRuntime(runtimes)).Unkill(ctx, flags.Arg(0))
	if err != nil {
		return reportChatRefusal("unkill", err, flags.Arg(0), stdout, stderr)
	}
	fmt.Fprintf(stdout, "unkilled %s\n", id)
	return 0
}

func runChatResolve(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat resolve", "usage: pfm chat resolve <target>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	name := flags.Arg(0)
	seat, err := chatVerbs(firstRuntime(runtimes)).Resolve(context.Background(), name, "")
	var refusal pfmchat.Refusal
	if errors.As(err, &refusal) {
		return reportChatRefusal("resolve", err, name, stdout, stderr)
	}
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat resolve: %v\n", err)
		return codeUndelivered
	}
	socket := filepath.Base(seat.Target.SocketPath) // a tmux socket's -L name; a Herdr socket is addressed by path
	if seat.Target.Backend == pfmcall.HerdrBackend {
		socket = seat.Target.SocketPath
	}
	fmt.Fprintf(stdout, "%s\t%s\t%s\n", socket, seat.Session, seat.ID)
	return 0
}

func runChatCapture(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat capture", "usage: pfm chat capture <target>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	captured, err := chatVerbs(firstRuntime(runtimes)).Capture(context.Background(), flags.Arg(0), 0)
	if err != nil {
		return reportChatRefusal("capture", err, flags.Arg(0), stdout, stderr)
	}
	fmt.Fprint(stdout, captured.Text)
	return 0
}

func runChatRecover(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat recover", "usage: pfm chat recover <thread-id|rollout-path>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	result, err := chatVerbs(firstRuntime(runtimes)).Recover(context.Background(), flags.Arg(0))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat recover: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "messages=%d carried=%d malformed=%d\n", result.Messages, result.Carried, result.Malformed)
	fmt.Fprintf(stdout, "recovered thread %s\n", result.ThreadID)
	fmt.Fprintf(
		stdout,
		"  %s\n  %s\n  %s\n",
		filepath.Join(result.Folder, "brief.md"),
		filepath.Join(result.Folder, "compaction-memory.md"),
		filepath.Join(result.Folder, "transcript.md"),
	)
	fmt.Fprintf(
		stdout,
		"\nBrief a replacement seat with:\n  pfm chat call <socket> 'RECOVERY: read %s, then compaction-memory.md, then the end of transcript.md.'\n",
		filepath.Join(result.Folder, "brief.md"),
	)
	return 0
}

func runChatNameContext(
	ctx context.Context,
	args []string,
	stdout, stderr io.Writer,
	runtimes ...commandRuntime,
) (code int) {
	flags := cli.NewFlagSet("chat name", "usage: pfm chat name <target> <name>", stderr)
	if parseCode, ok := cli.ParseFlags(flags, args); !ok {
		return parseCode
	}
	if flags.NArg() < 2 {
		flags.Usage()
		return 2
	}
	name := strings.TrimSpace(strings.Join(chatrouter.MessageWords(flags, args), " "))
	if name == "" || strings.ContainsAny(name, "\r\n\x00") {
		fmt.Fprintln(stderr, "pfm chat name: name must be one non-empty line")
		return 2
	}
	if err := naming.ValidateLabel(name); err != nil {
		fmt.Fprintf(stderr, "pfm chat name: %v\n", err)
		return 2
	}
	defer func() { pfmchat.RecordVerb(ctx, "name", code) }()
	id, err := chatVerbs(firstRuntime(runtimes)).Name(ctx, flags.Arg(0), name)
	if err != nil {
		return reportChatRefusal("name", err, flags.Arg(0), stdout, stderr)
	}
	fmt.Fprintf(stdout, "named %s -> %s\n", id, name)
	return 0
}

func runChatEnd(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) (code int) {
	// The hidden worker form pfm itself starts to close a Herdr seat's pane outside its session.
	if len(args) == 2 && args[0] == "--native-end-worker" {
		return runNativeEndWorker(context.Background(), args[1], stderr, firstRuntime(runtimes))
	}
	flags := cli.NewFlagSet("chat end", "usage: pfm chat end <target>", stderr)
	if parseCode, ok := cli.ParseFlags(flags, args); !ok {
		return parseCode
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	defer func() { pfmchat.RecordVerb(context.Background(), "end", code) }()
	id, err := chatVerbs(firstRuntime(runtimes)).End(context.Background(), flags.Arg(0))
	if err != nil {
		return reportChatRefusal("end", err, flags.Arg(0), stdout, stderr)
	}
	fmt.Fprintf(stdout, "ended %s\n", id)
	return 0
}

// runNativeEndWorker's stderr is its end-{seat}.log, so its steps land there, the failure line
// included: the steps write it once.
func runNativeEndWorker(ctx context.Context, seat string, stderr io.Writer, runtime *commandRuntime) int {
	effective, err := pfmconfig.RuntimeOrDefault(runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat end: runtime: %v\n", err)
		return 1
	}
	if err := pfmchat.EndNativeWorker(ctx, seat, effective.Paths, stderr); err != nil {
		return 1
	}
	return 0
}

func runChatSatellite(
	verb string,
	args []string,
	_ io.Reader,
	stdout, stderr io.Writer,
	env paths.Env,
	clk clock.Clock,
	runtimes ...commandRuntime,
) int {
	switch verb {
	case "find":
		return runChatFind(args, stdout, stderr, runtimes...)
	case "save":
		return runChatSaveContext(context.Background(), args, stdout, stderr, runtimes...)
	case branchAction:
		return runChatBranch(args, stdout, stderr, env, clk, runtimes...)
	case "ls":
		return runChatLS(args, stdout, stderr, clk, runtimes...)
	case "history":
		return runChatHistory(args, stdout, stderr, runtimes...)
	case link.VerbComms:
		return link.Comms(args, stdout, stderr, defaultClock(clk), runtimeLinks(firstRuntime(runtimes)),
			runtimes[0].Paths, commandRunner)
	default:
		fmt.Fprintf(stderr, "pfm chat: unsupported compatibility command %q\n", verb)
		return 2
	}
}
