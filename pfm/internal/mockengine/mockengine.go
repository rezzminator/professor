// Package mockengine is the scripted stand-in for the four engines pfm drives
// — Claude Code, Codex, OpenCode and omp — selected by argv[0]'s basename. It speaks
// only the protocol doors pfm consumes: the TUI pane shapes internal/call
// matches, the hooks and statusline from settings.json and --settings, the transcript
// and rollout files internal/transcript and internal/index read, the OpenCode
// session store, omp's session files, and the MCP-over-HTTP handshake. Behaviour comes from a JSON
// scenario (MOCK_ENGINE_SCENARIO); a shape pfm has not pinned is refused by
// name (ExitUnpinned), never invented.
//
// Entry point: Main. The other files:
//
//   - argv_engine.go: the engine a run plays — argv[0], the override, or a Claude native build's version name.
//   - scenario.go: the scenario, its load and its refusal of a timed act no control FIFO could end.
//   - scenario_inline.go: the inline `mock-engine: ` directive a prompt carries, in place of the script's steps.
//   - scenario_script.go: the running script — defaults resolved, the step cursor and the file it persists in.
//   - scenario_step.go: one scripted step — its kinds, fields and validation.
//   - pane.go: the TUI every engine shares — the idle loop, a turn and its steps, /exit.
//   - pane_busy.go: a busy turn — its footer, its end on the mock's clock or its gate file, keys meanwhile.
//   - pane_trust.go: Claude Code's folder-trust dialog the pane opens on.
//   - pane_resize.go: the pump of keys from stdin, and the redraw a resized terminal takes.
//   - pane_screen.go: the screen the TUI repaints — history, footer or menu, composer, statusline.
//   - agents.go: the background agents behind an idle composer — their rows, Claude's wait row, a
//     gated agent's end and the turn that reports it.
//   - tty.go: the raw terminal and the key decoder.
//   - codex_serve.go: `codex app-server`, one request a line over stdio, and the thread a listening one hosts.
//   - codex_serve_screen.go: the app server listening on a unix socket and the `--remote` screen on it.
//   - claude.go: Claude Code — its pane, hooks fired per beat, transcript, statusline, headless -p.
//   - claude_record.go: the Claude transcript records and their writer.
//   - claude_turn_end.go: how a Claude turn ends short of a reply — an interrupt, an API error — and its AI title.
//   - claude_live.go: what a running Claude shows others — its sessions record, its messaging socket.
//   - claude_module.go: crosschat's module inside Claude Code — the orders it takes and answers.
//   - claude_permission.go: Claude's tool permission dialog — the call it holds, Yes going on, No or Escape rejecting.
//   - claude_mcp.go: the MCP servers a launch or a plugin declares, and the server/discover probe Claude's client sends before initialize.
//   - claude_config.go: an engine's self-doctor, and the global config backup and write a Claude start makes.
//   - claude_api.go: the Messages request a headless Claude sends ANTHROPIC_BASE_URL, settings env applied.
//   - claude_background_job.go: a chat sent to a background job — continued-in record, successor, bg-spare daemon.
//   - claude_resume.go: a resumed Claude transcript's title and a fork's seeded copy, written at its first prompt.
//   - claude_tooluse.go: Claude's PostToolUse beat and the tool response it carries.
//   - claude_shell_snapshot.go: the tool shell — Claude's zsh snapshot of the owner's shell, sh otherwise.
//   - hooks.go: the settings hook documents and the answers a hook gives.
//   - hooks_run.go: running one hook command under its timeout, its output in files an orphan cannot hold.
//   - hook_continue.go: the turn that goes on with what a hook told the model — a Stop block, crosschat's messages.
//   - statusline.go: a settings layer's statusLine and one run of its command, aborted as Claude aborts it.
//   - session_end.go: SessionEnd hooks that outlive a hangup on every engine, and Claude's session end.
//   - codex.go: Codex — its pane, rollout and MCP handshake.
//   - codex_serve.go: `codex app-server`, and the screen `codex --remote` runs on it.
//   - codex_hooks.go: Codex's hook trust and its hooks.json state.
//   - codex_fire.go: the trusted hooks.json handlers a Codex session fires, at each beat it plays.
//   - codex_live.go: what a running Codex keeps for others — crosschat's server and the `codex queue` it reads.
//   - opencode.go: OpenCode — `opencode run`, its TUI and session store.
//   - opencode_serve.go: OpenCode's `serve` HTTP API.
//   - opencode_plugin.go: pfm's Herdr reporter plugin as OpenCode loads it — start, working, title, idle and end.
//   - opencode_screen.go: the message box, prompts and terminal title OpenCode draws.
//   - opencode_live.go: crosschat's OpenCode plugin — one watch told what the session does.
//   - omp.go: omp — its command line, `omp -p` and the pane's start.
//   - omp_session.go: an omp session's identity and file — begun, found, loaded or forked.
//   - omp_record.go: the entries an omp session writes, its title slot, and what the pane asks of it.
//   - cli.go: the engines' non-chat verbs (plugin marketplace and install records).
//   - control.go: the Scenario.Control FIFO's reader and the commands it applies to the mock's clock (only
//     its test moves it), its timed waits and its looks.
//   - control_reader.go: the FIFO's one-reader lock, opened at the mock's first timed act.
//   - control_clock.go: the mock's clock itself and clockBound, a bound the real engine enforces, on that clock.
//   - jail.go: the mock's presence on a jailed host — its /proc entry and sid crumb.
//   - README.md: the real-engine behaviour each fake step exists for, and the real flows no suite plays.
package mockengine

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// The engine names are argv[0] spellings: each descriptor's Binary
// (internal/engine/builtin.go), never restated here.
var (
	engineClaude   = pfmengine.MustLookup(pfmengine.Claude).Binary
	engineCodex    = pfmengine.MustLookup(pfmengine.Codex).Binary
	engineOpenCode = pfmengine.MustLookup(pfmengine.OpenCode).Binary
	engineOMP      = pfmengine.MustLookup(pfmengine.OMP).Binary
)

// Spellings shared by the engines' records and command lines.
const (
	roleUser        = "user"
	roleAssistant   = "assistant"
	roleDeveloper   = "developer"
	sourceStartup   = "startup"
	sourceClear     = "clear"
	sourceResume    = "resume"
	flagModel       = "--model"
	flagSession     = "--session"
	blockText       = "text"
	blockToolResult = "tool_result"
	blockInputText  = "input_text"
	blockOutputText = "output_text"
	keyType         = "type"
	keyCWD          = "cwd"
	keyContent      = "content"
	keyInput        = "input"
	keyArguments    = "arguments"
	keySource       = "source"
	fixtureProvider = "fixture"
)

// process is one mock engine run: the engine, its argv, its streams, the
// resolved scenario and the host facts every mode shares.
type process struct {
	ctx      context.Context
	engine   string
	args     []string
	stdin    io.Reader
	stdout   io.Writer
	stderr   io.Writer
	env      func(string) string
	script   *script
	cwd      string
	pid      int
	recorder recorder
	// control is the Scenario.Control FIFO's reader, opened at the first timed act (control.go).
	control     *controlChannel
	controlOnce sync.Once
	listenOnce  sync.Once
	// refused is the error that ended this mock: it could not read its control FIFO (control_reader.go listen).
	refused error
	// abort ends ctx, with its cause.
	abort context.CancelCauseFunc
	// hostLinks hold the write ends of the links a bg-spare reads its host's life from.
	hostLinks []*os.File
	// unplayed are the texts put before the model that no turn has answered yet, stopBlocks the blocks in a row the
	// Stop hooks of this turn answered (hook_continue.go).
	unplayed   []string
	stopBlocks int
}

// Main is the whole mock: argv0 selects the engine, args are its command line,
// env is the process environment. It returns the process exit code.
func Main(
	ctx context.Context,
	argv0 string,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	env func(string) string,
) int {
	engine, err := argvEngine(argv0, env(EnvEngine))
	if err != nil {
		fmt.Fprintf(stderr, "mock-engine: %v\n", err)
		return ExitUsage
	}
	scenario, err := LoadScenario(env(EnvScenario), engine)
	if err != nil {
		fmt.Fprintf(stderr, "mock-engine: %v\n", err)
		return ExitUsage
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "mock-engine: resolve cwd: %v\n", err)
		return ExitUsage
	}
	ctx, abort := context.WithCancelCause(ctx)
	defer abort(nil)
	proc := &process{
		ctx: ctx, abort: abort, engine: engine, args: args, stdin: stdin, stdout: stdout, stderr: stderr, env: env,
		script: newScript(scenario, engine), cwd: cwd, pid: os.Getpid(),
		recorder: recorder{dir: scenario.RecordDir},
	}
	defer proc.closeControl()
	if err := proc.script.resume(env(EnvScenario)); err != nil {
		fmt.Fprintf(stderr, "mock-engine: %v\n", err)
		return ExitUsage
	}
	if err := proc.recorder.write("argv", strings.Join(append([]string{engine}, args...), "\n")+"\n"); err != nil {
		fmt.Fprintf(stderr, "mock-engine: %v\n", err)
		return ExitUsage
	}
	for _, arg := range args {
		if arg == "--version" {
			fmt.Fprintln(stdout, proc.script.Version)
			return 0
		}
	}
	if code, answered := answerCLI(proc); answered {
		return code
	}
	code := serveEngine(proc)
	if proc.controlRefused() != nil {
		return ExitUsage
	}
	return code
}

// serveEngine plays the engine the run is: Claude Code, Codex, omp or OpenCode.
func serveEngine(proc *process) int {
	switch proc.engine {
	case engineClaude:
		return serveClaude(proc)
	case engineCodex:
		return serveCodex(proc)
	case engineOMP:
		return serveOMP(proc)
	default:
		return serveOpenCode(proc)
	}
}

// recorder appends the mock's own telemetry under a directory the scenario
// names. It is evidence for a test, never the judge; an empty dir records
// nothing.
type recorder struct {
	dir string
}

func (rec recorder) write(name, content string) error {
	if rec.dir == "" {
		return nil
	}
	if err := os.MkdirAll(rec.dir, 0o700); err != nil {
		return fmt.Errorf("create record dir %s: %w", rec.dir, err)
	}
	file, err := os.OpenFile(filepath.Join(rec.dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open record %s: %w", name, err)
	}
	if _, err := file.WriteString(content); err != nil {
		_ = file.Close()
		return fmt.Errorf("write record %s: %w", name, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close record %s: %w", name, err)
	}
	return nil
}

// appendLine adds one line to a file the engine owns, creating it and its
// directory on first use — the append-only shape every transcript reader
// (internal/transcript.ReadLines, internal/transcript.From) expects.
func appendLine(path string, line []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("append %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// touchFile creates an empty file (and its directory) when none exists.
func touchFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// stamp is the RFC3339 millisecond timestamp Claude and Codex write.
func stamp(now time.Time) string {
	return now.UTC().Format("2006-01-02T15:04:05.000Z")
}
