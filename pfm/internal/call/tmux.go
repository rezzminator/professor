package call

import (
	"context"
	"strings"

	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TmuxCaller invokes tmux against an explicit socket pathname.
type TmuxCaller struct {
	Binary string
}

func (tmux TmuxCaller) Capture(
	ctx context.Context,
	socketPath, target string,
	styled bool,
) (string, error) {
	arguments := []string{"capture-pane", "-t", target, "-p", "-J"}
	if styled {
		arguments = append(arguments, "-e")
	}
	output, err := tmux.command(ctx, socketPath, arguments...).Output()
	return string(output), err
}

func (tmux TmuxCaller) CurrentSession(
	ctx context.Context,
	socketPath string,
) (string, error) {
	output, err := tmux.command(
		ctx,
		socketPath,
		"display-message",
		"-p",
		"#{session_name}",
	).Output()
	return strings.TrimSpace(string(output)), err
}

func (tmux TmuxCaller) SendLiteral(
	ctx context.Context,
	socketPath, target, text string,
) error {
	return tmux.command(
		ctx,
		socketPath,
		"send-keys",
		"-t",
		target,
		"-l",
		"--",
		text,
	).Run()
}

func (tmux TmuxCaller) SendKey(
	ctx context.Context,
	socketPath, target, key string,
) error {
	return tmux.command(
		ctx,
		socketPath,
		"send-keys",
		"-t",
		target,
		key,
	).Run()
}

// WindowName reads the tmux window name backing a target, the human thread
// name pfm sets on codex panes.
func (tmux TmuxCaller) WindowName(
	ctx context.Context,
	socketPath, target string,
) (string, error) {
	output, err := tmux.command(
		ctx,
		socketPath,
		"display-message",
		"-t",
		target,
		"-p",
		"#{window_name}",
	).Output()
	return strings.TrimSpace(string(output)), err
}

func (tmux TmuxCaller) command(
	ctx context.Context,
	socketPath string,
	arguments ...string,
) *pfmtmux.Cmd {
	return pfmtmux.Exec(ctx, tmux.Binary, socketPath, arguments...)
}
