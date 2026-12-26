package call

import (
	"context"
	"fmt"
)

const (
	herdrRecentLines = 1000
	HerdrBackend     = "herdr"
	backendHerdr     = HerdrBackend
	backendTmux      = "tmux"
)

func herdrCapture(ctx context.Context, target Target, lines int) (string, string, error) {
	return herdrCaptureSource(ctx, target, lines, "recent", "")
}

func herdrCaptureFormat(ctx context.Context, target Target, lines int, format string) (string, string, error) {
	return herdrCaptureSource(ctx, target, lines, "visible", format)
}

func herdrCaptureSource(ctx context.Context, target Target, lines int, source, format string) (string, string, error) {
	if target.SocketPath == "" || target.Pane == "" {
		return "", "", fmt.Errorf("herdr capture: socket and pane are required")
	}
	target, err := ProveHerdrTarget(ctx, target)
	if err != nil {
		return "", "", err
	}
	return herdrReadPane(ctx, target, lines, source, format)
}

func supportedBackend(backend string) bool {
	return backend == "" || backend == backendTmux || backend == backendHerdr
}

// SendLiteral writes literal input to the explicitly resolved seat.
func (engine *Engine) SendLiteral(ctx context.Context, target Target, text string) error {
	switch target.Backend {
	case "", backendTmux:
		return engine.tmux.SendLiteral(ctx, target.SocketPath, target.Pane, text)
	case backendHerdr:
		_, err := herdrSendText(ctx, target, text, "pane.send_text")
		return err
	default:
		return fmt.Errorf("unsupported seat backend %q", target.Backend)
	}
}
