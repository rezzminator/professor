// Package chatrouter is pfm's side of crosschat, the engine under `pfm chat`:
// a verb pfm moved onto it asks crosschat and answers in pfm's own types, codes and words.
//
// Entry points:
//   - NewVerbs (verbs.go): Verbs, the chat verbs one command calls: Last, Capture, Keys.
//   - Verbs.Call (call.go): one message, signed or refused, kept in the comms ledger.
//   - Verbs.Status (reading.go), Whoami, Resolve (whoami.go), Chats (chats.go), Stream, Watch (reading_follow.go),
//     Read, History, Recover, Save, Transcript (transcripts.go): the reads.
//     A name crosschat does not know is found before a read streams it (resolve.go).
//   - Verbs.Find (find.go): the Claude transcripts holding an excerpt.
//   - Verbs.Name, Kill, Unkill, End, Exit (acting.go): a chat named or closed.
//   - Verbs.Ask (acting_ask.go): a message whose answer is awaited.
//   - Verbs.ScheduleSet, ScheduleList, ScheduleRemove (acting_schedule.go): timed messages.
//   - Verbs.FireSchedules (acting_move.go): the due ones fired, pfm's stored ones moved over first.
//   - Verbs.Reload (reload.go): the account, cache, model and effort of a reload in crosschat's terms, or handed to
//     the chat's own omp (reload_omp.go); Verbs.OMPReloadEntry (reload_omp_entry.go): what that omp asks of pfm.
//   - Verbs.BusySessions (busy.go): the sessions with a turn running, the busy probe of `pfm reap`.
//   - Verbs.New (birth.go; birth_prompt.go: what its prompt came to), Branch (birth_branch.go): a chat started.
//   - BirthAccount (birth_account.go): the account a new chat runs on, or the refusal of one outside the roster.
//   - Verbs.Typed (birth_typed.go): a chat a person starts by typing its engine, in the terminal it is typed in.
//   - Verbs.PlanSeat (seat_plan.go): the launch line of a chat crosschat starts by its own settings.
//   - Verbs.Open, Switch (birth_open.go), Space (birth_space.go): a chat put before a person, or filed.
//   - LocateCrosschat (this file): the crosschat binary, or the one error naming the fix.
//   - Router.connect, conn.ask (this file): the one MCP client door, `crosschat mcp` over stdio.
//   - Router.Run (this file): the command line door, for what MCP cannot carry (an attach, a stream).
//
// acting_schedule_unseen.go: ScheduleList's mark of a fire since the chat was last opened.
// schedule_table.go: the schedule rows and last-fire failures shown in a terminal.
// help.go: the chat command index, help requests and literal message boundaries.
// background_agent.go: whether a chat is a Claude background agent, and its open through the agent opener.
// birth_trust.go: whether a new Codex chat's folder is already trusted or refused.
// chats_lost.go: which ended chats went with their Herdr pane; chats_servers.go: every terminal server asked at once.
// killed.go: pfm's kill ledger kept true to crosschat's kills, and the chats a schedule wakes.
// live.go: each running chat's state and unseen schedule fire, for the picker's rows.
// seat.go: the pane of tmux or Herdr a chat's terminal is, as a person names it.
// shown.go: the shell line that shows an opened chat.
// reload_args.go: the words of `pfm chat reload`.
// request.go: Request, one crosschat verb as a tool call or a command line.
// shapes.go: crosschat's JSON read into pfm's own shapes (ls rows, last, call result, schedule).
// launch.go: Launch, pfm's full launch line in crosschat's terms.
// seat_args.go: the words crosschat and a caller spell for an engine, read apart for that plan.
// seat_recipe.go: SeatRecipe, what a new chat's launcher is handed, and the launcher program itself.
// fake.go: FakeCrosschat, crosschat's MCP server played in-process behind deps.Runner for tests (fake_usage.go: the flags it takes).
package chatrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
)

// EnvBin names a crosschat build to run in place of the installed one.
const EnvBin = "CROSSCHAT_BIN"

// VerbsCapability is the experimental client capability that makes crosschat's MCP server list every
// request/response verb as a tool, beside the tools it lists to a model.
const VerbsCapability = "crosschat/verbs"

// crosschat's exit codes that pfm words itself.
const (
	codeFailed     = 1
	codeUsage      = 2 // or an ambiguous address
	codeNotRunning = 3
	codeNoSuchChat = 4
	codeNoTerminal = 9
)

// A crosschat that is not there, or cannot be executed, is what `pfm install` puts in place; one that runs and
// fails is what it keeps, so only a rebuild replaces it.
const (
	fixMissing = "install it with `pfm install --yes`"
	fix        = "install it with `make -C pfm host-install` in the Professor clone"
)

// Router reaches crosschat: Bin through Runner.
type Router struct {
	Bin    string
	Runner deps.Runner
	getenv func(string) string // the environment pfm itself runs in
	// Env is laid over this process's environment for crosschat: where it starts chats.
	Env []string
	// Outlives starts crosschat outside the user service that runs pfm, so a tmux server it starts survives
	// that service.
	Outlives bool
}

// command is argv and its environment (nil this process's own) as router starts them.
func (router Router) command(args ...string) (argv, environ []string, err error) {
	argv = append([]string{router.Bin}, args...)
	if router.Env == nil && !router.Outlives {
		return argv, nil, nil
	}
	environ = paths.ApplyEnv(os.Environ(), nil, router.Env)
	if !router.Outlives {
		return argv, environ, nil
	}
	scoped, err := servicemanager.ScopeArgv(servicemanager.Native(), router.getenv, router.Runner.LookPath, argv)
	if err != nil {
		return nil, nil, err
	}
	if len(scoped) > len(argv) {
		environ = servicemanager.WithoutInvocationID(environ)
	}
	return scoped, environ, nil
}

// LocateCrosschat is the crosschat pfm runs: $CROSSCHAT_BIN, else the installed one (paths.CrosschatBinary).
func LocateCrosschat(env paths.Env, runner deps.Runner) (Router, error) {
	bin := env.Get(EnvBin)
	if bin == "" {
		home, err := env.Home()
		if err != nil {
			return Router{}, fmt.Errorf("find crosschat: %w", err)
		}
		bin = paths.CrosschatBinary(env, home)
	}
	if err := paths.ExecutableFile(bin); err != nil {
		return Router{}, fmt.Errorf("crosschat is not usable at %s: %w — %s", bin, err, fixMissing)
	}
	return Router{Bin: bin, Runner: runner, getenv: env.Get}, nil
}

// Answer is one crosschat tool result.
type Answer struct {
	Exit int
	// Text is what crosschat's command line prints for the verb, its error line when it failed.
	Text string
	// JSON is the structured content's result: the verb's own JSON (nil when it has none).
	JSON json.RawMessage
}

// conn is one running `crosschat mcp`; every question of one pfm verb shares it.
type conn struct {
	bin     string
	process deps.Process
	session *mcp.ClientSession
	errs    *bytes.Buffer
	// stopped is a server broken has already killed and reaped.
	stopped bool
}

// serverExitWait bounds how long Wait holds `crosschat mcp`'s pipes once it exited, so a child of
// the server still holding them never hangs an answered call.
const serverExitWait = 5 * time.Second

// connect starts `crosschat mcp` and opens a session declaring VerbsCapability.
func (router Router) connect(ctx context.Context) (*conn, error) {
	server := &conn{bin: router.Bin, errs: &bytes.Buffer{}}
	argv, environ, err := router.command("mcp")
	if err != nil {
		return nil, err
	}
	server.process, err = router.Runner.Start(
		ctx,
		argv,
		deps.StartOptions{
			Env:        environ,
			StdinPipe:  true,
			StdoutPipe: true,
			Stderr:     server.errs,
			WaitDelay:  serverExitWait,
		},
	)
	if err != nil {
		if cut := cutShort(ctx, "start"); cut != nil {
			return nil, cut
		}
		return nil, fmt.Errorf("start %s mcp: %w — %s", router.Bin, err, fix)
	}
	stdin, err := server.process.StdinPipe()
	if err != nil {
		return nil, server.broken(ctx, "stdin", err)
	}
	stdout, err := server.process.StdoutPipe()
	if err != nil {
		return nil, server.broken(ctx, "stdout", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "pfm", Version: "1"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Experimental: map[string]any{VerbsCapability: map[string]any{}}},
	})
	server.session, err = client.Connect(ctx, &mcp.IOTransport{Reader: stdout, Writer: stdin}, nil)
	if err != nil {
		return nil, server.broken(ctx, "initialize", err)
	}
	return server, nil
}

// cutShort is the failure of a step pfm itself stopped waiting for, nil while ctx still runs: it says nothing of
// crosschat, so it names no fix.
func cutShort(ctx context.Context, step string) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("pfm stopped waiting for crosschat: %s: %w", step, ctx.Err())
}

// broken stops a crosschat that did not answer and says so with what it printed, unless pfm cut the call short; no
// question follows it.
func (server *conn) broken(ctx context.Context, step string, err error) error {
	cut := cutShort(ctx, step) // read before the stop below: a cancel during it is not why the step failed
	if killErr := server.process.Kill(); killErr != nil {
		err = errors.Join(err, fmt.Errorf("stop it: %w", killErr))
	}
	_ = server.process.Wait() // reaped only; the step's own error is the answer
	server.stopped = true
	if cut != nil {
		return cut
	}
	if tail := strings.TrimSpace(server.errs.String()); tail != "" {
		err = fmt.Errorf("%w (it printed: %s)", err, tail)
	}
	return fmt.Errorf("crosschat at %s is broken: %s: %w — %s", server.bin, step, err, fix)
}

// close ends the server; how it exits says nothing about the answers already read.
func (server *conn) close() {
	if server.stopped {
		return
	}
	if server.session.Close() != nil {
		_ = server.process.Kill()
	}
	_ = server.process.Wait()
}

// ask calls request's tool. An error is a crosschat that did not answer, never a verb that failed.
func (server *conn) ask(ctx context.Context, request Request) (Answer, error) {
	result, err := server.session.CallTool(ctx, &mcp.CallToolParams{Name: request.Tool, Arguments: request.Args})
	if err == nil {
		var answer Answer
		if answer, err = readAnswer(result); err == nil {
			return answer, nil
		}
	}
	return Answer{}, server.broken(ctx, "tool "+request.Tool, err)
}

// readAnswer reads a tool result: its text, and its structured content, which must carry exit.
func readAnswer(result *mcp.CallToolResult) (Answer, error) {
	var answer Answer
	var text strings.Builder
	for _, content := range result.Content {
		if part, ok := content.(*mcp.TextContent); ok {
			text.WriteString(part.Text)
		}
	}
	answer.Text = text.String()
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return Answer{}, fmt.Errorf("read structured content: %w", err)
	}
	var exit struct {
		Exit   *int            `json:"exit"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &exit); err != nil || exit.Exit == nil {
		return Answer{}, fmt.Errorf("answered without an exit code in its structured content (%s): %s",
			raw, answer.Text)
	}
	answer.Exit, answer.JSON = *exit.Exit, exit.Result
	return answer, nil
}

// Run runs request as crosschat's command line, its stdio passed through: a verb MCP cannot carry
// (an attach hands this terminal over, a stream follows). It returns crosschat's exit code.
func (router Router) Run(
	ctx context.Context, request Request, stdin io.Reader, stdout, stderr io.Writer,
) (int, error) {
	argv, environ, err := router.command(request.Argv()...)
	if err != nil {
		return codeFailed, err
	}
	process, err := router.Runner.Start(ctx, argv,
		deps.StartOptions{Env: environ, Stdin: stdin, Stdout: stdout, Stderr: stderr})
	if err != nil {
		if cut := cutShort(ctx, "start"); cut != nil {
			return codeFailed, cut
		}
		return codeFailed, fmt.Errorf("start %s: %w — %s", router.Bin, err, fix)
	}
	if waitErr := process.Wait(); waitErr != nil {
		code := deps.ExitCode(waitErr)
		if code < 0 {
			if cut := cutShort(ctx, "tool "+request.Tool); cut != nil {
				return codeFailed, cut // the cancel itself ended crosschat
			}
			return codeFailed, fmt.Errorf("%s %s: %w", router.Bin, request.Tool, waitErr)
		}
		return code, nil
	}
	return 0, nil
}
