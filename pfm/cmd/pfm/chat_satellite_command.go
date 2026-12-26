package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const branchAction = "branch"

func runChatFind(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet("chat find", "usage: pfm chat find <excerpt-file>", stderr)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	runtime, err := pfmconfig.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat find: %v\n", err)
		return 2
	}
	match, alternatives, err := findTranscript(flags.Arg(0), &runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat find: %v\n", err)
		return 2
	}
	fmt.Fprintf(stderr, "Matched session: %s (%d/%d needles hit)\n", match.ID, match.Hits, match.Needles)
	if match.First != "" || match.Last != "" {
		fmt.Fprintf(stderr, "Range: %s -> %s\n", match.First, match.Last)
	}
	if len(alternatives) > 0 {
		fmt.Fprintln(stderr, "Other candidates (hits, file):")
		for _, candidate := range alternatives {
			fmt.Fprintf(stderr, "  %d %s\n", candidate.Hits, candidate.Path)
		}
	}
	fmt.Fprintf(stdout, "%s\t%s\n", match.ID, match.Path)
	return 0
}

// findTranscript is the excerpt search in the CLI's display contract: the best
// match and at most four runners-up.
func findTranscript(
	excerptPath string,
	runtime *commandRuntime,
) (pfmchat.TranscriptMatch, []pfmchat.TranscriptMatch, error) {
	matches, err := chatVerbs(runtime).Find(context.Background(), excerptPath)
	if err != nil {
		return pfmchat.TranscriptMatch{}, nil, err
	}
	alternatives := matches[1:]
	if len(alternatives) > 4 {
		alternatives = alternatives[:4]
	}
	return matches[0], alternatives, nil
}

func runChatReadExcerpt(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(stderr, "usage: pfm chat read <excerpt-file> [last-N-lines]")
		return 2
	}
	limit := 0
	if len(args) == 2 {
		value, err := strconv.Atoi(args[1])
		if err != nil || value < 1 {
			fmt.Fprintln(stderr, "usage: pfm chat read <excerpt-file> [last-N-lines]")
			return 2
		}
		limit = value
	}
	runtime, err := pfmconfig.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat read: %v\n", err)
		return 2
	}
	match, _, err := findTranscript(args[0], &runtime)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat read: %v\n", err)
		return 2
	}
	entries, err := chatVerbs(&runtime).Transcript(context.Background(), match.Path)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat read: %v\n", err)
		return 1
	}
	body := transcript.Markdown(entries)
	if limit > 0 {
		body = transcript.LastLines(body, limit)
	}
	sidDir := runtime.Paths.SIDDir
	if sidDir == "" {
		resolved, err := paths.Resolve()
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat read: resolve output directory: %v\n", err)
			return 1
		}
		sidDir = resolved.SIDDir
	}
	chatLoadsDir, err := filepath.Abs(filepath.Join(sidDir, paths.SIDScratchChatLoads))
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat read: resolve output directory: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(chatLoadsDir, 0o700); err != nil {
		fmt.Fprintf(stderr, "pfm chat read: create output directory: %v\n", err)
		return 1
	}
	out := filepath.Join(chatLoadsDir, match.ID+".md")
	var document strings.Builder
	fmt.Fprintf(
		&document,
		"# Loaded chat — session %s\n\nSource: %s\nRange: %s -> %s\nVisible chat text only — thinking and tool outputs are not recorded here.\n",
		match.ID,
		match.Path,
		match.First,
		match.Last,
	)
	if limit > 0 {
		fmt.Fprintf(&document, "(last %d lines)\n", limit)
	}
	document.WriteString("\n")
	document.WriteString(body)
	if err := os.WriteFile(out, []byte(document.String()), 0o600); err != nil {
		fmt.Fprintf(stderr, "pfm chat read: write %s: %v\n", out, err)
		return 1
	}
	fmt.Fprintf(stdout, "Extracted -> %s (%d lines)\n", out, strings.Count(document.String(), "\n"))
	return 0
}

func runChatSaveContext(
	ctx context.Context, args []string, stdout, stderr io.Writer, runtimes ...commandRuntime,
) int {
	fail := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "pfm chat save: "+format+"\n", args...)
		return 1
	}
	if len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(stderr, "usage: pfm chat save <target-file> [transcript-jsonl]")
		return 2
	}
	target, transcriptPath := args[0], ""
	if len(args) == 2 {
		transcriptPath = args[1]
	}
	users, err := chatVerbs(firstRuntime(runtimes)).Save(ctx, target, "", transcriptPath)
	if err != nil {
		return fail("%v", err)
	}
	// The environment snapshot is pfm's own: crosschat appends the transcript alone.
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail("open target: %v", err)
	}
	if _, err := fmt.Fprint(file, "\n---\n\n# ENVIRONMENT SNAPSHOT (script-dumped)\n\n"); err != nil {
		return fail("write snapshot: %v", errors.Join(err, file.Close()))
	}
	writeRepositorySnapshot(ctx, file, commandRunner)
	if err := file.Close(); err != nil {
		return fail("close target: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		return fail("stat target: %v", err)
	}
	fmt.Fprintf(
		stdout,
		"Appended transcript (%d user records) + env snapshot -> %s (%d bytes total)\n",
		users,
		target,
		info.Size(),
	)
	return 0
}

func runChatBranch(args []string, stdout, stderr io.Writer, env paths.Env, clk clock.Clock,
	runtimes ...commandRuntime,
) int {
	env = defaultEnv(env)
	clk = defaultClock(clk)
	flags := cli.NewFlagSet(
		"chat branch",
		"usage: pfm chat branch [--engine claude|codex] [--session-id ID] [--cwd DIR] "+
			"[--account N] [--name NAME] [name]",
		stderr,
	)
	requestedEngine := flags.String("engine", "", "engine of the session to fork")
	id := flags.String("session-id", "", "session id to fork")
	requestedCWD := flags.String("cwd", "", "project directory for the detached fork")
	account := flags.Int("account", 0, "configured engine account")
	requestedName := flags.String("name", "", "detached fork name")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if *requestedName != "" && flags.NArg() != 0 {
		flags.Usage()
		return 2
	}
	runtime, err := pfmconfig.OptionalRuntime(runtimes)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: load config: %v\n", err)
		return 1
	}
	ambient := resolve.CallerEnvironmentFrom(env)
	engineInput := strings.TrimSpace(*requestedEngine)
	if engineInput == "" {
		caller, _ := ambient.EngineSession()
		if caller == "" {
			fmt.Fprintln(stderr, "pfm chat branch: no ambient session id; pass --engine and --session-id")
			return 1
		}
		engineInput = string(caller)
	}
	engine, parseErr := pfmengine.Parse(engineInput)
	if parseErr != nil || (engine != pfmengine.Claude && engine != pfmengine.Codex) {
		fmt.Fprintf(stderr, "pfm chat branch: engine must be claude or codex: %v\n", parseErr)
		return 2
	}
	if *id == "" {
		*id = ambient.SessionOf(engine)
	}
	if strings.TrimSpace(*id) == "" || strings.ContainsAny(*id, "\r\n\x00") {
		fmt.Fprintln(stderr, "pfm chat branch: --session-id is required and must be one safe line")
		return 2
	}
	verbs := chatVerbs(&runtime)
	model, home, err := verbs.Parent(context.Background(), *id)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: resolve parent session: %v\n", err)
		return 1
	}
	// A fork inherits its parent's account and cache posture, not the caller's: never the primary
	// as a guess when the machine offers a choice of accounts.
	requestedAccount, forkCache1H, err := verbs.LaunchedAs(context.Background(), engine, *id, home)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: read launch record for %s: %v; continuing without it\n", *id, err)
	}
	if *account != 0 {
		requestedAccount = *account
	}
	if requestedAccount == 0 && runtime.Config.AccountChoices(engine) > 1 {
		fmt.Fprintf(stderr, "pfm chat branch: the account of session %s could not be resolved "+
			"(no launch record, no live seat naming it); pass --account N\n", *id)
		return 1
	}
	primary, primaryErr := fleet.PrimaryAccountOrImplicit(runtime.Paths, runtime.Config)
	if primaryErr != nil {
		fmt.Fprintf(stderr, "pfm chat branch: %v; account %d stands in\n", primaryErr, primary)
	}
	engine, selectedAccount, err := resolveRunEngineIDAccount(engine, requestedAccount, runtime.Config, primary)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: %v\n", err)
		return 1
	}
	binary := runtime.Config.Claude.Binary
	if engine == pfmengine.Codex {
		binary = runtime.Config.EffectiveCodex(selectedAccount).Binary
	}
	if _, err := commandRunner.LookPath(binary); err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: configured %s binary %q is not executable: %v\n", engine, binary, err)
		return 1
	}
	if pfmchat.ClaudeNeverPrompted(context.Background(), runtime, engine, *id, stderr) {
		fmt.Fprintf(stderr, "pfm chat branch: chat %s was never prompted: it has no conversation to branch\n", *id)
		return 1
	}
	choice, err := pfmchat.BirthBackend(context.Background(), "cli.branch", runtime.Config.Chat.Backend)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: %v\n", err)
		return spawn.FailureCode(err)
	}
	cwd := strings.TrimSpace(*requestedCWD)
	if cwd == "" {
		cwd, err = os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat branch: current directory: %v\n", err)
			return 1
		}
	}
	nameInput := *requestedName
	if flags.NArg() != 0 {
		nameInput = strings.Join(flags.Args(), " ")
	}
	name := sanitizeBranchName(nameInput)
	defaultName := strings.TrimSpace(name) == ""
	if defaultName {
		name = defaultBranchName(*id)
	}
	born, err := verbs.Branch(context.Background(), chatrouter.BranchRequest{
		LaunchInput: chatrouter.LaunchInput{
			Engine: engine, Account: selectedAccount, Directory: cwd, Name: name, Automatic: defaultName,
			Cache1H: forkCache1H, BranchOf: *id,
		},
		Terminal: chatrouter.FreshTerminal(choice, engine),
	})
	launchnotice.Print(stderr, "pfm chat branch", born.Launch.Warnings)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat branch: %v\n", err)
		return 1
	}
	parent := transcript.Truncate(*id, 8)
	if born.Seat.Backend == spawn.BackendHerdr {
		fmt.Fprintf(stdout, "Branched %s… as %q into Herdr pane %s (socket %s) — live in pfm ls; "+
			"open it with pfm chat open %q.\n", parent, name, born.Seat.Pane, born.Seat.SocketPath, name)
		return 0
	}
	fmt.Fprintf(stdout, "Branched %s… as %q", parent, name)
	if model != "" && engine == pfmengine.Claude {
		fmt.Fprintf(stdout, " on %s", model)
	}
	fmt.Fprintf(stdout, " into detached socket %s — waiting in pfm ls; open later with pfm chat open %q.\n",
		filepath.Base(born.Seat.SocketPath), name)
	return 0
}

func sanitizeBranchName(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(" ._-", r) {
			return r
		}
		return -1
	}, value)
}

func defaultBranchName(id string) string {
	parent, err := store.SessionLabel(context.Background(), id, store.WithWarningWriter(io.Discard))
	if err != nil {
		parent = ""
	}
	if strings.TrimSpace(parent) == "" {
		parent = transcript.Truncate(id, 8)
	}
	name := strings.TrimSpace(sanitizeBranchName(parent + "-branch"))
	if name == "" {
		return branchAction
	}
	return name
}

// runChatHistory is the native port of the retired history.sh compatibility
// script: read a chat's on-disk transcript as deep as its tail carries, not
// bounded to a live pane's visible scrollback.
func runChatHistory(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	flags := cli.NewFlagSet(
		"chat history",
		"usage: pfm chat history <sid-prefix|jsonl-path> [messages] [project-slug]",
		stderr,
	)
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() < 1 || flags.NArg() > 3 {
		flags.Usage()
		return 2
	}
	sid := flags.Arg(0)
	count := 20
	if flags.NArg() >= 2 {
		parsed, err := strconv.Atoi(flags.Arg(1))
		if err != nil || parsed < 1 {
			fmt.Fprintf(stderr, "pfm chat history: messages must be a positive integer, got %q\n", flags.Arg(1))
			return 2
		}
		count = parsed
	}
	slug := flags.Arg(2)
	if slug == "" {
		cwd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "pfm chat history: current directory: %v\n", err)
			return 1
		}
		slug = strings.ReplaceAll(cwd, "/", "-")
	}
	path, messages, err := chatVerbs(firstRuntime(runtimes)).History(context.Background(), sid, count, slug)
	if err != nil {
		fmt.Fprintf(stderr, "pfm chat history: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "== %s · last %d messages ==\n", path, count)
	for _, message := range messages {
		fmt.Fprintf(stdout, "\n───── %s · %s ─────\n%s\n", message.Timestamp, message.Role, message.Text)
	}
	return 0
}

// modalKeyDelay is the pause between a dialog's keys, long enough for it to redraw its choice.
const modalKeyDelay = 200 * time.Millisecond

// runChatModal denies a dialog: down to its choice, then Enter.
func runChatModal(args []string, stdout, stderr io.Writer, runtimes ...commandRuntime) int {
	if len(args) != 3 || args[1] != "deny" {
		fmt.Fprintln(stderr, "usage: pfm chat modal <target> deny <down-count>")
		return 2
	}
	count, err := strconv.Atoi(args[2])
	if err != nil || count < 0 {
		fmt.Fprintln(stderr, "usage: pfm chat modal <target> deny <down-count>")
		return 2
	}
	keys := pfmchat.KeysRequest{Keys: append(slices.Repeat([]string{"Down"}, count), "Enter"), Delay: modalKeyDelay}
	if _, err := chatVerbs(firstRuntime(runtimes)).Keys(context.Background(), args[0], keys); err != nil {
		return reportChatRefusal("modal", err, args[0], stdout, stderr)
	}
	fmt.Fprintf(stdout, "modal denied on %s\n", args[0])
	return 0
}
