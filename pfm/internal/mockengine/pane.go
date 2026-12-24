package mockengine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// paneEngine is what one engine's TUI contributes to the shared pane loop:
// its glyphs and footer spellings, and the files it writes for every beat.
type paneEngine interface {
	// composerGlyph is the prompt marker (❯ for Claude, › for Codex).
	composerGlyph() string
	// busyLine renders the working footer for an elapsed turn; "" is unpinned.
	busyLine(elapsed time.Duration, usage Tokens) string
	// compactedLine is the receipt a finished compaction leaves on the pane.
	compactedLine() string
	// start fires SessionStart and lays down the session's first records.
	start(resumed bool) error
	// prompt fires UserPromptSubmit; a non-empty reason blocks the prompt.
	prompt(text string) (blocked string, err error)
	recordUser(text string) error
	recordAssistant(reply string, usage Tokens) error
	// tool fires PreToolUse and records the call; a non-empty reason means it
	// was denied.
	tool(step Step) (denied string, err error)
	compact(step Step) error
	rename(name string) error
	background(step Step) (row string, err error)
	mcp(step Step) error
	// clear ends the session with reason "clear" and starts a fresh one.
	clear() error
	// finish fires SessionEnd with the given reason and releases the seat.
	finish(reason string) error
	// statusLine refreshes the line shown under the composer.
	statusLine(usage Tokens) (string, error)
	// statusRefresh is how often the engine re-runs its statusline besides its
	// own events (Claude's statusLine.refreshInterval); 0 never.
	statusRefresh() time.Duration
}

// runPane drives an engine's TUI until it exits and returns the exit code.
func runPane(proc *process, engine paneEngine, launchPrompt string, resumed bool) int {
	if engine.busyLine(0, Tokens{}) == "" || engine.compactedLine() == "" {
		warn(
			proc.stderr,
			"%s pane shapes are unpinned — supply pane.busy and pane.compacted in the scenario",
			proc.engine,
		)
		return ExitUnpinned
	}
	restore, err := rawTerminal(proc.stdin, proc.stderr)
	if err != nil {
		warn(proc.stderr, "%v", err)
		return ExitUsage
	}
	defer restore()
	if err := engine.start(resumed); err != nil {
		warn(proc.stderr, "start: %v", err)
		return ExitUsage
	}
	loop := &paneLoop{proc: proc, engine: engine, screen: &pane{glyph: engine.composerGlyph()}}
	if every := engine.statusRefresh(); every > 0 {
		ticker := proc.clock().NewTicker(every)
		defer ticker.Stop()
		loop.statusDue = ticker.C()
	}
	if codex, ok := engine.(interface{ composerPlaceholder() string }); ok {
		loop.screen.placeholder = codex.composerPlaceholder()
	}
	if proc.engine == engineClaude {
		loop.screen.rule = claudeComposerRule
	}
	loop.screen.openCode = proc.engine == engineOpenCode
	if proc.engine == engineCodex {
		// Codex repaints in an alternate screen so old busy footers cannot
		// remain in tmux scrollback after the caller's turn ends.
		if _, err := proc.stdout.Write([]byte("\x1b[?1049h")); err != nil {
			warn(proc.stderr, "enter Codex alternate screen: %v", err)
			return ExitUsage
		}
		defer func() {
			if _, err := proc.stdout.Write([]byte("\x1b[?1049l")); err != nil {
				warn(proc.stderr, "leave Codex alternate screen: %v", err)
			}
		}()
	}
	loop.keys = readKeys(proc.ctx, proc.stdin)
	if proc.engine == engineClaude && proc.script.TrustDialog {
		if code, exited := loop.trustDialog(); exited {
			return code
		}
	}
	loop.refreshStatus(proc.script.Tokens)
	loop.paint()
	if launchPrompt != "" {
		if code, exited := loop.submit(launchPrompt); exited {
			return code
		}
	}
	return loop.run()
}

// claudeRepositoryTrustFrame is the dialog Claude Code draws in a git
// repository: unnumbered, its cursor opening on "No, exit".
func claudeRepositoryTrustFrame(directory string, confirm bool) string {
	exitRow, yesRow := " ❯ No, exit", "   Yes, I trust this repository"
	if confirm {
		exitRow, yesRow = "   No, exit", " ❯ Yes, I trust this repository"
	}
	return "\x1b[2J\x1b[H" + strings.Join([]string{
		" Trust this repository?",
		"",
		" " + directory,
		"",
		" Files here can run code without asking.",
		"",
		exitRow,
		yesRow,
		"",
		" enter to confirm · esc to cancel",
	}, "\r\n") + "\r\n"
}

// inGitRepository reports whether directory or a parent of it holds .git. A
// level whose .git cannot be read is passed over for its parent.
func inGitRepository(directory string) bool {
	for {
		if _, err := os.Stat(filepath.Join(directory, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			return false
		}
		directory = parent
	}
}

// claudeTrustFrame is Claude Code's folder-trust dialog for directory; its
// confirm and exit rows are what internal/engine/trust_dialog.go reads.
func claudeTrustFrame(directory string) string {
	return "\x1b[2J\x1b[H" + strings.Join([]string{
		"Accessing workspace:",
		"",
		" " + directory,
		"",
		" Quick safety check: Is this a project you created or one you trust?",
		"",
		" ❯ 1. Yes, I trust this folder",
		"   2. No, exit",
		"",
		" Enter to confirm · Esc to cancel",
	}, "\r\n") + "\r\n"
}

// trustDialogDeclined is the exit code of a pane whose folder-trust dialog
// was answered "No, exit".
const trustDialogDeclined = 1

// trustDialog holds the pane at Claude Code's folder-trust dialog, in the
// repository wording under a .git, until a key answers it. It reports exited when the engine ends there: declined, or its
// input or context gone.
func (loop *paneLoop) trustDialog() (int, bool) {
	repository := inGitRepository(loop.proc.cwd)
	confirm := false // the repository dialog's cursor is on its confirm row
	paint := func() bool {
		frame := claudeTrustFrame(loop.proc.cwd)
		if repository {
			frame = claudeRepositoryTrustFrame(loop.proc.cwd, confirm)
		}
		if _, err := loop.proc.stdout.Write([]byte(frame)); err != nil {
			loop.warn("paint the folder-trust dialog: %v", err)
			return false
		}
		return true
	}
	if !paint() {
		return ExitUsage, true
	}
	for {
		select {
		case <-loop.proc.ctx.Done():
			return 0, true
		case event, ok := <-loop.keys:
			if !ok {
				return 0, true
			}
			switch {
			case repository && event.kind == keyDown:
				confirm = true
				if !paint() {
					return ExitUsage, true
				}
			case repository && confirm && event.kind == keyEnter,
				!repository && event.kind == keyRune && event.r == '1':
				return 0, false
			case event.kind == keyEnter, event.kind == keyEscape,
				!repository && event.kind == keyRune && event.r == '2':
				return trustDialogDeclined, true
			}
		}
	}
}

// paneLoop owns the key loop and the turn machine over one pane.
type paneLoop struct {
	proc   *process
	engine paneEngine
	screen *pane
	keys   <-chan keyEvent
	// statusDue ticks every paneEngine.statusRefresh; nil never.
	statusDue <-chan time.Time
	usage     Tokens
	exiting   bool
	exitCode  int
	// painted is the frame on the screen now.
	painted string
}

// paint draws the screen when it changed: a frame equal to the one showing is
// not written again, so a busy turn's 50 ms tick clears and redraws the pane
// once a second, with its counter, and a capture between two ticks reads a
// whole frame.
func (loop *paneLoop) paint() {
	frame := loop.screen.render()
	if frame == loop.painted {
		return
	}
	if _, err := loop.proc.stdout.Write([]byte(frame)); err != nil {
		warn(loop.proc.stderr, "paint: %v", err)
		return
	}
	loop.painted = frame
}

// warn names a fault on the pane's terminal, which the engine's next frame
// must cover: the frame showing is forgotten, so it is drawn again.
func (loop *paneLoop) warn(format string, values ...any) {
	warn(loop.proc.stderr, format, values...)
	loop.painted = ""
}

// paintTyped draws after a typed key once no further key waits: like the
// engines' own TUIs, a burst of typed text is drawn once, never a whole frame
// per rune, so the Enter that ends the burst is read as soon as it arrives.
func (loop *paneLoop) paintTyped() {
	if len(loop.keys) == 0 {
		loop.paint()
	}
}

// refreshStatus re-runs the statusline into the screen's status line; a run
// that fails is named and keeps the line it had.
func (loop *paneLoop) refreshStatus(usage Tokens) {
	line, err := loop.engine.statusLine(usage)
	if err != nil {
		loop.warn("%v", err)
		return
	}
	loop.screen.status = line
}

// run is the idle loop: keys edit the composer, Enter submits, a menu takes
// digits and Enter, Escape cancels a menu. It returns the exit code once the
// engine ends (by /exit, a step, EOF or cancellation).
func (loop *paneLoop) run() int {
	for {
		select {
		case <-loop.proc.ctx.Done():
			return loop.finish("other", 0)
		case event, ok := <-loop.keys:
			if !ok {
				return loop.finish("other", 0)
			}
			if code, exited := loop.idleKey(event); exited {
				return code
			}
		case <-loop.agentsDue():
			if code, exited := loop.agentsEnded(); exited {
				return code
			}
		case <-loop.statusDue:
			// Repaint only a line that changed, or over a warning the run wrote: an idle pane stays still.
			loop.refreshStatus(loop.usage)
			loop.paint()
		}
	}
}

func (loop *paneLoop) idleKey(event keyEvent) (int, bool) {
	screen := loop.screen
	if screen.renameDraft != nil {
		loop.renameKey(event)
		loop.paint()
		return 0, false
	}
	if screen.menu != nil && screen.menu.Type == StepPermission && (event.kind == keyEnter || event.kind == keyEscape) {
		return loop.closePermission(event.kind == keyEnter && screen.selected == 1)
	}
	if screen.menu != nil {
		switch {
		case event.kind == keyEnter:
			loop.closeMenu(true)
		case event.kind == keyEscape:
			loop.closeMenu(false)
		case event.kind == keyRune && event.r >= '1' && event.r <= '9' && int(event.r-'0') <= len(screen.menu.Options):
			screen.selected = int(event.r - '0')
		}
		loop.paint()
		return 0, false
	}
	if loop.agentPanelKey(event) {
		loop.paint()
		return 0, false
	}
	if event.kind != keyEnter {
		screen.draft.apply(event)
		loop.paintTyped()
		return 0, false
	}
	line := screen.draft.take()
	loop.paint()
	if line == "" {
		return 0, false
	}
	return loop.submit(line)
}

func (loop *paneLoop) renameKey(event keyEvent) {
	screen := loop.screen
	switch event.kind {
	case keyEscape:
		screen.renameDraft, screen.renameError = nil, ""
	case keyEnter:
		name := strings.TrimSpace(screen.renameDraft.text())
		if name == "" {
			screen.renameError = codexRenameEmpty
			return
		}
		if err := loop.engine.rename(name); err != nil {
			loop.warn("rename: %v", err)
			screen.renameError = "Rename failed: " + err.Error()
			return
		}
		screen.renameDraft, screen.renameError = nil, ""
		loop.refreshStatus(loop.usage)
	default:
		screen.renameDraft.apply(event)
		screen.renameError = ""
	}
}

// closeMenu answers the open menu. A menu opened by /exit with background
// work is the one whose confirmation ends the process.
func (loop *paneLoop) closeMenu(confirmed bool) {
	screen := loop.screen
	if confirmed && screen.menu.Name == exitMenuName && screen.selected == 1 {
		screen.menu = nil
		loop.exitCode, loop.exiting = 0, true
		return
	}
	screen.menu = nil
}

// exitMenuName tags the /exit confirmation Claude Code shows over background
// work (pfmcall.ExitDialogOpen matches its ❯ row; reload and the kill-exit
// finisher press Enter on it).
const exitMenuName = "exit-dialog"

// exitByPrompt is the SessionEnd reason of an engine its user ended with /exit.
const exitByPrompt = "prompt_input_exit"

// submit handles one submitted line: a slash command or a prompt.
func (loop *paneLoop) submit(line string) (int, bool) {
	proc, screen := loop.proc, loop.screen
	if err := proc.recorder.write("prompts", line+"\n"); err != nil {
		warn(proc.stderr, "%v", err)
	}
	if history, ok := loop.engine.(interface{ recordHistory(line string) error }); ok {
		if err := history.recordHistory(line); err != nil {
			warn(proc.stderr, "prompt history: %v", err)
		}
	}
	word, rest, _ := strings.Cut(line, " ")
	switch word {
	case "/exit":
		return loop.exit()
	case "/compact":
		step := Step{Type: StepCompact}
		if next := loop.peekStep(); next != nil && next.Type == StepCompact {
			step = *next
			proc.script.advance(1)
		}
		if codex, ok := loop.engine.(interface{ compactBusyDuration(Step) time.Duration }); ok {
			proceed, err := loop.busy(proc.clock().Now(), codex.compactBusyDuration(step), "")
			if err != nil {
				warn(proc.stderr, "compact busy footer: %v", err)
			}
			if !proceed || err != nil {
				screen.footer = ""
				loop.paint()
				return 0, false
			}
		}
		if err := loop.engine.compact(step); err != nil {
			warn(proc.stderr, "compact: %v", err)
			screen.footer = ""
			loop.paint()
			return 0, false
		}
		screen.footer = ""
		screen.say(loop.engine.compactedLine())
		loop.paint()
		return 0, false
	case codexRenameCommand:
		if screen.placeholder != "" && strings.TrimSpace(rest) == "" {
			screen.renameDraft = &composer{}
			loop.paint()
			return 0, false
		}
		if err := loop.engine.rename(strings.TrimSpace(rest)); err != nil {
			warn(proc.stderr, "rename: %v", err)
		}
		// Codex repaints at once, Claude Code within its refreshInterval: either line carries the new name.
		loop.refreshStatus(loop.usage)
		loop.paint()
		return 0, false
	case "/resume":
		if loop.resumeInApp(strings.TrimSpace(rest)) {
			return 0, false
		}
	case "/clear":
		if err := loop.engine.clear(); err != nil {
			warn(proc.stderr, "clear: %v", err)
		}
		screen.history = nil
		loop.paint()
		return 0, false
	}
	// The engines draw a submitted prompt at once and run its hooks behind it; a hook that blocks the
	// prompt erases it. pfm's delivery proof reads the pane half a second after Enter.
	screen.say("> " + line)
	loop.paint()
	blocked, err := loop.engine.prompt(line)
	if err != nil {
		warn(proc.stderr, "prompt hooks: %v", err)
		return ExitUnpinned, true
	}
	if blocked != "" {
		screen.history[len(screen.history)-1] = "⎿ Blocked by hook: " + blocked
		loop.paint()
		return 0, false
	}
	if err := loop.engine.recordUser(line); err != nil {
		warn(proc.stderr, "record prompt: %v", err)
	}
	code, exited := loop.turn(proc.script.forPrompt(line))
	if exited {
		return code, true
	}
	for len(screen.queued) > 0 {
		next := screen.queued[0]
		screen.queued = screen.queued[1:]
		if code, exited := loop.submit(next); exited {
			return code, true
		}
	}
	return 0, false
}

func (loop *paneLoop) peekStep() *Step {
	running := loop.proc.script
	if running.position >= len(running.Steps) {
		return nil
	}
	return &running.Steps[running.position]
}

// turn runs scenario steps until a terminal one. Keys typed while the turn
// is busy edit the composer; Enter queues the draft; Escape interrupts.
func (loop *paneLoop) turn(running *script) (int, bool) {
	proc, screen := loop.proc, loop.screen
	started := proc.clock().Now()
	for {
		step := running.next()
		switch step.Type {
		case StepTurn:
			reply, busyMS, usage := running.turnReply(step)
			if proceed, _ := loop.busy(started, time.Duration(busyMS)*time.Millisecond, ""); !proceed {
				return loop.interrupted()
			}
			loop.usage = usage
			if err := loop.engine.recordAssistant(reply, usage); err != nil {
				warn(proc.stderr, "record reply: %v", err)
			}
			if stopper, ok := loop.engine.(interface{ stop() error }); ok {
				if err := stopper.stop(); err != nil {
					warn(proc.stderr, "Stop: %v", err)
				}
			}
			screen.footer = ""
			screen.say("⏺ " + reply)
			loop.refreshStatus(usage)
			loop.paint()
			return 0, false
		case StepHold:
			proceed, err := loop.busy(started, 0, step.UntilGone)
			if err != nil {
				warn(proc.stderr, "hold: %v", err)
				return ExitUnpinned, true
			}
			if !proceed {
				return loop.interrupted()
			}
		case StepToolCall:
			denied, err := loop.engine.tool(step)
			if err != nil {
				warn(proc.stderr, "tool %s: %v", step.Tool, err)
				return ExitUnpinned, true
			}
			for _, row := range toolRows(step.Tool, denied) {
				screen.say(row)
			}
			loop.paint()
		case StepBackgroundAgent:
			row, err := loop.engine.background(step)
			if err != nil {
				warn(proc.stderr, "background agent: %v", err)
			}
			if row != "" {
				agent := agentRow{line: row, name: step.Name, gate: step.UntilGone, busyMS: step.BusyMS}
				screen.agents.rows = append(screen.agents.rows, agent)
			}
			loop.paint()
		case StepCompact:
			if err := loop.engine.compact(step); err != nil {
				warn(proc.stderr, "compact: %v", err)
			}
			screen.say(loop.engine.compactedLine())
			loop.paint()
		case StepMCP:
			if err := loop.engine.mcp(step); err != nil {
				warn(proc.stderr, "mcp: %v", err)
				return ExitUnpinned, true
			}
		case StepMenu:
			screen.footer = ""
			screen.menu = &step
			screen.selected = step.Selected
			if screen.selected == 0 {
				screen.selected = 1
			}
			loop.paint()
			return 0, false
		case StepCrash:
			_, _ = loop.busy(started, 150*time.Millisecond, "")
			return step.ExitCode, true
		case StepExit:
			return loop.finish("other", step.ExitCode), true
		case StepAPIError:
			return loop.failTurn(running, step, started)
		case StepAITitle:
			if code, exited := loop.titleTurn(step); exited {
				return code, true
			}
		case StepPermission:
			return loop.openPermission(running, step)
		case StepBackgroundJob:
			if code, exited := loop.backgroundJob(); exited {
				return code, true
			}
		}
	}
}

// interrupted ends a turn Escape cut short; Claude Code records the interrupt
// in its transcript and fires no hook.
func (loop *paneLoop) interrupted() (int, bool) {
	if interrupter, ok := loop.engine.(interface{ interrupt() error }); ok && loop.proc.ctx.Err() == nil {
		if err := interrupter.interrupt(); err != nil {
			warn(loop.proc.stderr, "record interrupt: %v", err)
		}
	}
	loop.screen.footer = ""
	loop.screen.say("⎿ Interrupted")
	loop.paint()
	return 0, false
}

// exit is the /exit choreography: SessionEnd fires, and with background work
// live a confirmation menu opens whose Enter ends the process.
func (loop *paneLoop) exit() (int, bool) {
	screen := loop.screen
	if len(screen.agents.rows) > 0 {
		screen.menu = &Step{
			Type: StepMenu, Name: exitMenuName, Options: []string{"Exit and stop tasks", "Stay"}, Selected: 1,
		}
		screen.selected = 1
		loop.paint()
		return loop.awaitExitMenu()
	}
	return loop.finish(exitByPrompt, 0), true
}

// awaitExitMenu keeps the loop running until the exit menu is confirmed or
// cancelled; the ordinary idle loop cannot express "confirmed means quit".
func (loop *paneLoop) awaitExitMenu() (int, bool) {
	for loop.screen.menu != nil {
		select {
		case <-loop.proc.ctx.Done():
			return loop.finish("other", 0), true
		case event, ok := <-loop.keys:
			if !ok {
				return loop.finish("other", 0), true
			}
			loop.idleKey(event)
			if loop.exiting {
				return loop.finish(exitByPrompt, loop.exitCode), true
			}
		}
	}
	return 0, false
}

func (loop *paneLoop) finish(reason string, code int) int {
	if reason == exitByPrompt {
		loop.screen.left = true
		loop.paint()
	}
	if err := loop.engine.finish(reason); err != nil {
		loop.warn("finish: %v", err)
	}
	return code
}

// claudeBusyLine is the working footer in the words internal/call/guards.go:13
// matches: "esc to interrupt", "(Ns ·" and "N tokens" are each a pin.
func claudeBusyLine(elapsed time.Duration, usage Tokens) string {
	seconds := int(elapsed.Seconds())
	return "✻ Thinking… (" + strconv.Itoa(seconds) + "s · ↑ " + strconv.FormatInt(usage.Output+usage.Input, 10) +
		" tokens · esc to interrupt)"
}
