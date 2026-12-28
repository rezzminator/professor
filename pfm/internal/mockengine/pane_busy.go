package mockengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"time"
)

// busy paints the working footer until the duration passes on the mock's clock (or, with a gate
// file, until it disappears), pumping keys meanwhile. Its end is armed on the clock before the
// first footer paints, so a test that sees the footer can step the clock to it. It returns
// (false, nil) when Escape interrupted the turn or the context ended, and a non-nil error when the
// gate file could not be statted for a reason other than its confirmed absence — a permission
// error or a vanished parent directory must never be read as "the gate is gone, proceed" the same
// way removal is.
func (loop *paneLoop) busy(started time.Time, duration time.Duration, gate string) (bool, error) {
	screen := loop.screen
	clk := loop.proc.clock()
	deadline := clk.Now().Add(duration)
	var due <-chan time.Time
	if gate == "" && duration > 0 {
		timer := clk.NewTimer(duration)
		defer timer.Stop()
		due = timer.C()
	}
	for {
		screen.footer = loop.engine.busyLine(clk.Now().Sub(started), loop.proc.script.Tokens)
		loop.paintTyped()
		done := false
		if gate != "" {
			_, err := os.Stat(gate)
			switch {
			case err == nil:
				done = false
			case errors.Is(err, fs.ErrNotExist):
				done = true
			default:
				return false, fmt.Errorf("stat hold gate %s: %w", gate, err)
			}
		} else {
			done = !clk.Now().Before(deadline)
		}
		if done {
			return true, nil
		}
		select {
		case <-loop.proc.ctx.Done():
			return false, nil
		case event, ok := <-loop.keys:
			if !ok {
				return false, nil
			}
			switch event.kind {
			case keyResize:
				screen.footer = loop.engine.busyLine(clk.Now().Sub(started), loop.proc.script.Tokens)
				loop.repaint()
			case keyEscape:
				return false, nil
			case keyEnter:
				line := screen.draft.take()
				if _, claude := loop.engine.(*claudeSession); claude && line == commandExit {
					loop.leaving = true // Claude Code runs /exit at once, never queued behind the turn
					return false, nil
				}
				if line != "" {
					screen.queued = append(screen.queued, line)
				}
			default:
				screen.draft.apply(event)
			}
		case <-loop.statusDue:
			loop.refreshStatus(loop.usage)
		case <-due:
		case <-loop.proc.lookAgain():
		}
	}
}

// incoming is the prompts an engine takes from outside its terminal, nil while a menu waits for its answer.
func (loop *paneLoop) incoming() <-chan string {
	engine, takes := loop.engine.(interface{ incoming() <-chan string })
	if !takes || loop.screen.menu != nil {
		return nil
	}
	return engine.incoming()
}

// renamed is the names an engine's session takes from outside its terminal, nil for one that takes none.
func (loop *paneLoop) renamed() <-chan string {
	if engine, takes := loop.engine.(interface{ renamed() <-chan string }); takes {
		return engine.renamed()
	}
	return nil
}

// takeName renames the session to name and repaints the status line that shows it.
func (loop *paneLoop) takeName(name string) {
	if err := loop.engine.rename(name); err != nil {
		loop.warn("rename: %v", err)
	}
	loop.refreshStatus(loop.usage)
	loop.paint()
}

// show publishes status in the record an engine keeps of its running session.
func (loop *paneLoop) show(status string) {
	engine, shows := loop.engine.(interface{ showStatus(string) error })
	if !shows {
		return
	}
	if err := engine.showStatus(status); err != nil {
		loop.warn("%v", err)
	}
}

// turn plays one turn, then what hooks told the model meanwhile, and publishes what the engine does during and
// after it.
func (loop *paneLoop) turn(running *script) (int, bool) {
	loop.proc.stopBlocks = 0
	for {
		loop.show(claudeBusy)
		code, exited := loop.playSteps(running)
		if exited {
			return code, true
		}
		if loop.screen.menu != nil {
			loop.show(claudeWaiting)
			return code, false
		}
		told, more := loop.proc.nextUnplayed()
		if !more {
			loop.show(claudeIdle)
			return code, false
		}
		loop.screen.say("⎿ " + told)
		loop.paint()
		running = loop.proc.script.forPrompt(told)
	}
}

func (loop *paneLoop) peekStep() *Step {
	running := loop.proc.script
	if running.position >= len(running.Steps) {
		return nil
	}
	return &running.Steps[running.position]
}

// claudeBusyLine is the working footer in the words internal/call/guards.go:13
// matches: "esc to interrupt", "(Ns ·" and "N tokens" are each a pin.
func claudeBusyLine(elapsed time.Duration, usage Tokens) string {
	seconds := int(elapsed.Seconds())
	return "✻ Thinking… (" + strconv.Itoa(seconds) + "s · ↑ " + strconv.FormatInt(usage.Output+usage.Input, 10) +
		" tokens · esc to interrupt)"
}
