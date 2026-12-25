package reload

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/herdr"
)

// ready waits until the native chat in the pane is idle with an empty
// composer: before /exit (stash parks a draft), and once the reborn chat runs
// (reborn, its new process proven by wait) before its --then turn. The reborn
// chat's frame is judged by rebornComposerDrawn, and a draft on it is polled
// to the bound: only one still there at the last read refuses the turn.
func (n *nativeReload) ready(ctx context.Context, stash, reborn bool) error {
	stable, quiet, tries := 0, 2, n.options.IdleTries
	pane := n.pane()
	pace := clock.Pace{Clock: n.options.Clock, Every: n.options.Poll}
	if reborn {
		// No turn is ending here: the first ready frame is the event waited for,
		// and the call that types the turn reads the composer again.
		// The looks keep the wait's whole bound, IdleTries polls.
		quiet = 1
		if pace.Every > thenBootPoll {
			tries = int(time.Duration(tries) * pace.Every / thenBootPoll)
			pace.Every = thenBootPoll
		}
	}
	attempt := 0
	wait := func() error {
		full, err := pace.Next(ctx)
		if full {
			attempt++
		}
		return err
	}
	// agentUnread is the last Herdr agent read that told nothing: it waits
	// without reading the screen and names itself if the tries run out.
	var agentUnread error
	// draftLeft is the reborn chat's draft the last read showed.
	var draftLeft error
	for attempt < tries {
		draftLeft = nil
		early := n.options.Clock.Now().Before(n.settled)
		screen, err := pane.capture(ctx)
		if err != nil {
			return err
		}
		if err := refuseSelector(ctx, pane, screen); err != nil && early {
			stable = 0
			if err := wait(); err != nil {
				return err
			}
			continue
		} else if err != nil {
			return fmt.Errorf("native reload: %w", err)
		}
		if n.request.Engine == pfmengine.Claude {
			body, err := herdr.SeatRequest(
				ctx,
				n.target.SocketPath,
				"agent.get",
				map[string]string{"target": n.target.Pane},
			)
			var refusal *herdr.Refusal
			if reborn && errors.As(err, &refusal) && refusal.Code == herdr.AgentNotFound {
				// The reborn Claude runs before Herdr registers it: --then waits,
				// where a refusal before /exit means the target is gone.
				agentUnread = fmt.Errorf("native reload read agent: %w", err)
				stable = 0
				if err := wait(); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return fmt.Errorf("native reload read agent: %w", err)
			}
			var state struct {
				Type  string `json:"type"`
				Agent *struct {
					Status string `json:"agent_status"`
				} `json:"agent"`
			}
			agentUnread = nil
			if err := json.Unmarshal(body, &state); err != nil {
				agentUnread = fmt.Errorf("decode native reload agent: %w", err)
			} else if state.Type != "agent_info" || state.Agent == nil {
				agentUnread = errors.New("native reload malformed agent_info")
			}
			// Herdr vetoes only a chat waiting on its user; one it has not
			// classified yet waits; idleness is the screen's call, as on the tmux path.
			// Claude stays working while background shells or sub-agents run
			// behind an idle composer, and only the footer shows a live turn.
			// An unread or unrecognized state polls without reading the screen.
			settled := false
			if agentUnread == nil {
				switch status := state.Agent.Status; status {
				case "blocked":
					if early {
						break // Herdr may still show the prompt the calling turn just answered
					}
					return fmt.Errorf("native reload target is %s", status)
				case "unknown":
					// Herdr holds a Claude it has just found in "unknown" through its
					// startup grace (3 s); a reload typed then waits it out.
					agentUnread = errors.New("native reload target is unknown")
				case "idle", "done", "working":
					settled = true
				default:
					agentUnread = fmt.Errorf("native reload unknown agent state %q", status)
				}
			}
			if !settled {
				stable = 0
				if err := wait(); err != nil {
					return err
				}
				continue
			}
		}
		drawn := composerDrawn(screen)
		if reborn {
			drawn = rebornComposerDrawn(n.request.Engine, screen)
		}
		if !drawn || pfmcall.IsFooterBusy(n.request.Engine, screen) {
			stable = 0
		} else {
			empty, draft, err := reloadComposerEmpty(screen, pane.styled(ctx))
			if err != nil {
				return err
			}
			if !empty {
				switch {
				case early: // the prompt that called the reload may still sit there
				case reborn:
					draftLeft = composerDraftError(draft)
				case !stash:
					return fmt.Errorf("native reload: %w", composerDraftError(draft))
				default:
					if err := pane.key(ctx, "C-s"); err != nil {
						return fmt.Errorf("stash native reload draft: %w", err)
					}
					stash = false
				}
				stable = 0
			} else {
				stable++
				if stable >= quiet {
					n.idle = screen
					return nil
				}
			}
		}
		if err := wait(); err != nil {
			return err
		}
	}
	if draftLeft != nil {
		return fmt.Errorf("native reload: %w", draftLeft)
	}
	notSent := "/exit was not typed"
	if reborn {
		notSent = "the --then message was not sent"
	}
	if agentUnread != nil {
		return fmt.Errorf("native reload: Herdr never reported the chat's state (%w); %s", agentUnread, notSent)
	}
	return fmt.Errorf("native reload: chat still busy or input box not ready; %s", notSent)
}
