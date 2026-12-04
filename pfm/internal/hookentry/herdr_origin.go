package hookentry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

func reportToHerdr(args []string, stdin io.Reader, stderr io.Writer, deps herdrDeps) int {
	reporter := &herdrReporter{deps: deps, stderr: stderr, seq: uint64(deps.now().UnixNano())}
	options, err := parseHerdrOptions(args)
	if err != nil {
		reporter.warn("pfm internal herdr-state: %v\n%s", err, herdrStateUsage)
		return 1
	}
	reporter.options = options
	reporter.session = options.session
	if options.engine == pfmengine.Claude && !options.event.FiredByTmux() {
		reporter.fired = reporter.firedSeq()
	}
	var payload herdrPayload
	if !options.event.FiredByTmux() {
		// Read every identity field before reporting, even after a large response.
		var skipped error
		payload, skipped, err = readHerdrPayload(stdin)
		if err != nil {
			const decodeFailure = "pfm internal herdr-state %s engine=%s: decode hook payload (skipped): %v"
			reporter.warn(decodeFailure, options.event, options.engine, err)
			return 0
		}
		if skipped != nil {
			reporter.warn("pfm internal herdr-state %s engine=%s: unreadable hook field taken as unknown: %v",
				options.event, options.engine, skipped)
		}
		if threadWithoutRollout(options.engine, payload) {
			return 0
		}
	}
	if payload.AgentID != "" && options.event != herdr.EventAgentStart && options.event != herdr.EventAgentStop &&
		!subagentToolEvent(options.engine, options.event, payload) {
		return 0
	}
	if options.event == herdr.EventAgentStart || options.event == herdr.EventAgentStop {
		if options.engine != pfmengine.Claude || payload.SessionID == "" || payload.AgentID == "" {
			reporter.warn("Claude subagent lifecycle requires session_id and agent_id (skipped)")
			return 0
		}
	}
	ctx, cancel := reporter.deadlineContext()
	defer cancel()
	if reporter.codexSubagent(ctx, payload) {
		return 0
	}
	reporter.syncReloadRule(ctx)
	if err := reporter.runActivity(ctx, payload); err != nil {
		reporter.warn("pfm internal herdr-state %s: %v (fail-open)", options.event, err)
	}
	return 0
}

// herdrFireWindow bounds how long before its run a hook's spawn may lie: an
// older process right under the engine is no hook spawn.
const herdrFireWindow = time.Minute

// firedSeq is when Claude fired a hook's event: the spawn of the process right
// under the engine in its ancestry, this hook or the shell Claude ran it in. Claude spawns its async hooks at their
// event, but under load one can run seconds later, past an interrupt Claude
// wrote meanwhile; ordered among main-turn events by its spawn (main_seq), the
// stale hook stays behind that interrupt's idle (herdr_watch.go), while its
// reports keep the run's seq every other writer orders by. With no process
// table, no Claude process above the hook, or no spawn within herdrFireWindow,
// it is the run's own time.
func (reporter *herdrReporter) firedSeq() uint64 {
	ran := reporter.seq // the run's own time, read as the reporter began
	now := time.Unix(0, int64(ran))
	if reporter.deps.started == nil {
		return ran
	}
	ancestry, err := reporter.hookAncestry()
	if err != nil {
		reporter.warn("pfm internal herdr-state %s: ordered by its run, not its spawn: %v",
			reporter.options.event, err)
		return ran
	}
	index := engineIndex(ancestry)
	// Only a Claude process spawns its hooks per event; under any other engine
	// (a launcher, a script standing in for Claude) the process below it may be
	// one long-lived child that ran every hook, its spawn no event's.
	if index < 1 || !pfmengine.MatchCommand(pfmengine.Claude, []string{ancestry[index].Command}, true) {
		return ran
	}
	spawn := ancestry[index-1].PID
	if index > 1 {
		// Claude runs each hook command through a shell's -c: any other
		// process between it and this hook ran before the event, not for it.
		argv, err := reporter.deps.cmdline(spawn)
		if err != nil {
			reporter.warn(
				"pfm internal herdr-state %s: ordered by its run, not its spawn: read the command line of pid %d: %v",
				reporter.options.event, spawn, err)
			return ran
		}
		if !shellRunsCommand(argv) {
			return ran
		}
	}
	spawned, err := reporter.deps.started(spawn)
	if err != nil {
		reporter.warn("pfm internal herdr-state %s: ordered by its run, not its spawn: read the start of pid %d: %v",
			reporter.options.event, spawn, err)
		return ran
	}
	if spawned.After(now) || now.Sub(spawned) > herdrFireWindow {
		return ran
	}
	return uint64(spawned.UnixNano())
}

// shellRunsCommand reports whether argv is a shell running one command
// string: `sh -c …`, `bash -lc …`.
func shellRunsCommand(argv []string) bool {
	if len(argv) < 2 || !isShellOrPfm(argv[0]) {
		return false
	}
	flag := argv[1]
	return strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "--") && strings.Contains(flag, "c")
}

// tmuxOrigin settles the tmux server and pane this run reports through. A
// tmux-fired verb names its socket; an engine-fired event reads $TMUX
// ("socket,server pid,session") and $TMUX_PANE. Codex never comes here: its
// hooks can run in the shared daemon's environment (runCodex).
func (reporter *herdrReporter) tmuxOrigin() {
	environment := resolve.EnvironmentOf(reporter.deps.getenv)
	reporter.tmuxPane = environment.TMUXPane
	if reporter.options.socket == "" {
		reporter.options.socket = environment.TmuxSocket()
	}
}

// herdrHookBytes bounds the whole stream, including discarded tool responses.
// Decoder.Token skips unknown values without retaining the whole payload. A
// single token and the selected fields are still bounded by this byte budget.
const (
	herdrHookBytes = 64 << 20
	herdrSourceKey = "source"
)

// herdrIdentityFields decide whose report this is; a value of the wrong type
// there fails the payload, while any other field is skipped as unknown.
var herdrIdentityFields = map[string]bool{
	"hook_event_name": true,
	"session_id":      true,
	"agent_id":        true,
	herdrSourceKey:    true,
}

func readHerdrPayload(input io.Reader) (payload herdrPayload, skipped, returnErr error) {
	limited := &io.LimitedReader{R: input, N: herdrHookBytes + 1}
	defer func() {
		if limited.N == 0 {
			returnErr = fmt.Errorf("hook payload exceeds %d bytes (skipped)", herdrHookBytes)
		}
	}()
	decoder := json.NewDecoder(limited)
	decoder.UseNumber()
	token, err := decoder.Token()
	if err != nil {
		return payload, skipped, fmt.Errorf("empty or unreadable hook object: %w", err)
	}
	if token != json.Delim('{') {
		return payload, skipped, fmt.Errorf("hook payload must be an object")
	}
	fields := map[string]any{
		"hook_event_name": &payload.HookEventName, "session_id": &payload.SessionID,
		"agent_id": &payload.AgentID, herdrSourceKey: &payload.Source, "reason": &payload.Reason,
		"notification_type": &payload.NotificationType, "message": &payload.Message,
		"tool_name": &payload.ToolName, "tool_input": &payload.ToolInput, "title": &payload.Title,
		"is_interrupt": &payload.IsInterrupt, "prompt": &payload.Prompt, "background_tasks": &payload.BackgroundTasks,
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return payload, skipped, fmt.Errorf("read hook field: %w", err)
		}
		name, ok := key.(string)
		if !ok {
			return payload, skipped, fmt.Errorf("hook field is not a string: %v", key)
		}
		name = strings.ToLower(name)
		if name == "transcript_path" {
			var path *string
			if err := decoder.Decode(&path); err != nil {
				return payload, skipped, fmt.Errorf("read hook transcript_path: %w", err)
			}
			payload.TranscriptNull = path == nil
			payload.TranscriptPath = ""
			if path != nil {
				payload.TranscriptPath = *path
			}
		} else if field, known := fields[name]; known {
			if err := decoder.Decode(field); err != nil {
				var typeErr *json.UnmarshalTypeError
				if herdrIdentityFields[name] || !errors.As(err, &typeErr) {
					return payload, skipped, fmt.Errorf("read hook %s: %w", name, err)
				}
				skipped = errors.Join(skipped, fmt.Errorf("hook %s: %w", name, err))
			}
		} else if err := skipHerdrValue(decoder, 0); err != nil {
			return payload, skipped, fmt.Errorf("skip hook %s: %w", name, err)
		}
	}
	if _, err := decoder.Token(); err != nil {
		return payload, skipped, fmt.Errorf("close hook object: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return payload, skipped, fmt.Errorf(
			"after hook object: %w",
			errors.Join(err, errors.New("expected end of input")),
		)
	}
	return payload, skipped, nil
}

func skipHerdrValue(decoder *json.Decoder, depth int) error {
	if depth > 1000 {
		return fmt.Errorf("hook nesting exceeds 1000 levels")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if delim, ok := token.(json.Delim); ok && (delim == '{' || delim == '[') {
		for decoder.More() {
			if delim == '{' {
				if _, err := decoder.Token(); err != nil {
					return fmt.Errorf("read skipped key: %w", err)
				}
			}
			if err := skipHerdrValue(decoder, depth+1); err != nil {
				return err
			}
		}
		if _, err := decoder.Token(); err != nil {
			return fmt.Errorf("close skipped value: %w", err)
		}
	}
	return nil
}

// Only Codex's internal memory thread explicitly names a null rollout; an
// absent key or an empty string is not that thread.
func threadWithoutRollout(engine pfmengine.ID, payload herdrPayload) bool {
	return engine == pfmengine.Codex && payload.TranscriptNull
}

// realProcInfo reads a process's parent and command name through the ProcFS
// (the kernel's table on Linux, sysctl on macOS, a fixture root in a jail).
func realProcInfo(procfs gather.ProcFS) func(int) (int, string, error) {
	return func(pid int) (int, string, error) {
		stat, err := procfs.Stat(pid)
		if err != nil {
			return 0, "", fmt.Errorf("read parent of pid %d: %w", pid, err)
		}
		if identity, ok := procfs.(gather.ProcIdentity); ok {
			process, err := identity.ProcessIdentity(pid)
			if err != nil {
				return 0, "", fmt.Errorf("read command of pid %d: %w", pid, err)
			}
			return stat.ParentPID, process.Command, nil
		}
		argv, err := procfs.Cmdline(pid)
		if err != nil || len(argv) == 0 {
			return 0, "", fmt.Errorf("read command of pid %d: %w", pid, errors.Join(err, errors.New("no argv")))
		}
		return stat.ParentPID, argv[0], nil
	}
}

// tmuxReadFailure distinguishes a late SessionEnd from a failed live read.
// Killing a chat server disconnects all of its clients. Herdr clears the
// agent on foreground exit; stale inherited pane names cannot safely release it.
func (reporter *herdrReporter) tmuxReadFailure(readErr error) error {
	if reporter.options.event != herdr.EventEnd || !gather.IsChatSocketName(filepath.Base(reporter.options.socket)) {
		return readErr
	}
	_, statErr := os.Stat(reporter.options.socket)
	if statErr == nil {
		return readErr
	}
	if !os.IsNotExist(statErr) {
		return errors.Join(readErr, fmt.Errorf("confirm ended tmux socket %s: %w", reporter.options.socket, statErr))
	}
	message := fmt.Sprintf(
		"pfm internal herdr-state end: tmux server %s already gone; foreground client exited: %v",
		reporter.options.socket,
		readErr,
	)
	fmt.Fprintln(reporter.stderr, "INFO", message)
	if reporter.deps.logInfo != nil {
		if err := reporter.deps.logInfo(herdrNoSession, reporter.deps.now(), message); err != nil {
			return fmt.Errorf("persist ended-server info: %w", err)
		}
	}
	return nil
}
