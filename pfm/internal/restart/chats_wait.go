package restart

import (
	"context"
	"errors"
	"fmt"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// chatWait is the one deadline every brought-back chat shares, and how the
// Herdr server start they all wait on went.
type chatWait struct {
	tools    serviceTools
	fleet    Fleet
	herdr    *herdrStarted
	deadline time.Time
}

// back polls until chat is live again on socket under a seat host other than
// before, within what is left of the shared deadline. A read that fails is
// kept as what was last seen and the poll goes on: the resume may still be
// writing the seat. A restored launch that failed (pfmchat.ErrRestartFailed)
// ends the wait at once, and a Herdr server that did not start again restores
// nothing, so no poll waits on either.
func (wait *chatWait) back(ctx context.Context, chat headless.Chat, socket string, before pfmchat.RestartSeatHost,
) (string, error) {
	if wait.herdr != nil && wait.herdr.err != nil {
		return "", fmt.Errorf("the Herdr server did not start again, so Herdr restored nothing; "+
			"reopen it by hand: pfm chat open %s", chat.ID)
	}
	if wait.deadline.IsZero() {
		wait.deadline = wait.tools.clock.Now().Add(chatBackWithin)
	}
	seen := "nothing read"
	up, err := wait.tools.waitFor(ctx, wait.deadline.Sub(wait.tools.clock.Now()), func() (bool, error) {
		back, detail, err := wait.fleet.Back(ctx, chat, socket, before)
		if errors.Is(err, pfmchat.ErrRestartFailed) {
			return false, err
		}
		if err != nil {
			seen = err.Error()
			return false, nil
		}
		seen = detail
		return back, nil
	})
	if errors.Is(err, pfmchat.ErrRestartFailed) {
		return "", fmt.Errorf("%w; reopen it by hand: pfm chat open %s", err, chat.ID)
	}
	if err != nil {
		return "", err
	}
	if !up {
		return "", fmt.Errorf("not live again within %s of the Herdr server start (last seen: %s); "+
			"reopen it by hand: pfm chat open %s", chatBackWithin, seen, chat.ID)
	}
	return "live again: " + seen, nil
}

// reload restarts chat in its pane through crosschat, which answers before the
// pane's new process runs: a tmux pane is polled for it, a Herdr pane's is not
// read and is reported as scheduled.
func (wait *chatWait) reload(ctx context.Context, chat headless.Chat) (string, error) {
	if chat.Backend == spawn.BackendHerdr {
		if err := wait.fleet.Reload(ctx, chat); err != nil {
			return "", err
		}
		return "reload scheduled (not verified: a Herdr pane's process is not read)", nil
	}
	before, err := wait.fleet.PanePID(ctx, chat)
	if err != nil {
		return "", fmt.Errorf("read its pane's process before the reload: %w", err)
	}
	if err := wait.fleet.Reload(ctx, chat); err != nil {
		return "", err
	}
	after, seen := before, error(nil)
	done, err := wait.tools.waitFor(ctx, reloadWithin, func() (bool, error) {
		after, seen = wait.fleet.PanePID(ctx, chat)
		return seen == nil && after != 0 && after != before, nil
	})
	if err != nil {
		return "", err
	}
	if !done {
		last := fmt.Sprintf("its pane still runs pid %d", before)
		if seen != nil {
			last = "its pane could not be read (" + stepLine(seen.Error()) + ")"
		}
		return "", fmt.Errorf("reload scheduled, but %s after %s; reopen it by hand: pfm chat open %s",
			last, reloadWithin, chat.ID)
	}
	return fmt.Sprintf("reloaded: the pane runs pid %d, not %d", after, before), nil
}

// reloadWithin bounds the wait for a reloaded pane's new process.
const reloadWithin = 90 * time.Second

// herdrStarted is how the restart's Herdr server start went: its error once it failed.
type herdrStarted struct {
	err error
}

// track wraps the Herdr server's start so every brought-back chat's start,
// which runs after it, reads how it went.
func (started *herdrStarted) track(start func(context.Context) (string, error)) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		detail, err := start(ctx)
		started.err = err
		return detail, err
	}
}
