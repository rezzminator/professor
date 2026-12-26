package call

import (
	"context"
	"fmt"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/gather"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// Screen is the one door through which code outside this package presses keys
// in, types into and reads a live chat's pane. *Engine is it: the target's own
// address (tmux socket and pane, or a proved Herdr seat) decides the host,
// once, here — kill, reload, status and spawn never pick a host's verb for
// themselves. Tests hand their own Screen in.
type Screen interface {
	SendKey(ctx context.Context, target Target, key string) error
	SendLiteral(ctx context.Context, target Target, text string) error
	CaptureScreen(ctx context.Context, target Target) (string, error)
	CaptureStyled(ctx context.Context, target Target) (string, error)
}

var _ Screen = (*Engine)(nil)

// CaptureScreen reads the target's visible frame, plain, with no history — the
// frame footer, composer and dialog checks read.
func (engine *Engine) CaptureScreen(ctx context.Context, target Target) (string, error) {
	return engine.captureVisible(ctx, target, false)
}

// CaptureStyled is CaptureScreen with the styling kept: the dim SGR that tells
// a composer's suggestion from a typed draft.
func (engine *Engine) CaptureStyled(ctx context.Context, target Target) (string, error) {
	return engine.captureVisible(ctx, target, true)
}

func (engine *Engine) captureVisible(ctx context.Context, target Target, styled bool) (string, error) {
	switch target.Backend {
	case "", backendTmux:
		screen, err := engine.tmux.Capture(ctx, target.SocketPath, target.Pane, styled)
		if err != nil {
			if gather.TmuxServerGone(err) {
				err = fmt.Errorf("%w: %w", gather.ErrServerGone, err) // the pane's chat ended
			}
			if stderr, _ := pfmtmux.ExitStderr(err); strings.TrimSpace(string(stderr)) != "" {
				return "", fmt.Errorf(
					"capture pane %s: %w: %s",
					target.Pane,
					err,
					strings.TrimSpace(string(stderr)),
				)
			}
			return "", fmt.Errorf("capture pane %s: %w", target.Pane, err)
		}
		return screen, nil
	case backendHerdr:
		format := ""
		if styled {
			format = "ansi"
		}
		return herdrRawCapture(ctx, target, format)
	default:
		return "", fmt.Errorf("capture: unsupported seat backend %q", target.Backend)
	}
}
