package spawn

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/themesync"
	"github.com/rezzminator/professor/pfm/internal/themetmux"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

// TmuxAdopter makes the tmux server a chat was started in one of the fleet's, through the configured socket
// directory alone, the same jailed shape action.TmuxExecutor uses.
type TmuxAdopter struct {
	Binary  string
	TmuxDir string
	// Titles is the resolved tmux.titles policy. NIL is the default (pfm owns
	// the terminal title), never "off": a client built without a machine
	// config keeps today's behaviour instead of silently handing the title to
	// the host.
	Titles *pfmconfig.TmuxTitles
	// applyTheme puts the theme on the server; nil is themesync.ApplyTmuxServer.
	// A test injects a recorder here.
	applyTheme func(ctx context.Context, servers themesync.TmuxServers, stateDir, socket string) error
	// Env is the host-environment seam (paths.Env); nil is paths.OSEnv{}.
	Env paths.Env
}

// EngineReachable proves the executable word a pane is about to run resolves
// from THIS process's environment — the same environment the pane's shell
// inherits. A pane whose command cannot resolve dies at launch and takes the
// fresh server with it, so the visible failure becomes "no server running":
// tmux named, the engine never mentioned. That silence is exactly how an MCP
// daemon under systemd's default PATH failed to spawn `claude` on a live box.
func EngineReachable(runner deps.Runner, binary string) error {
	if binary == "" {
		return nil
	}
	if strings.Contains(binary, "/") {
		info, err := os.Stat(binary)
		if err != nil {
			return fmt.Errorf(
				"engine binary %s is not on disk: %w — fix the configured <engine>.binary path",
				binary, err,
			)
		}
		if info.IsDir() || info.Mode()&0o111 == 0 {
			return fmt.Errorf("engine binary %s is not an executable file", binary)
		}
		return nil
	}
	if _, err := runner.LookPath(binary); err != nil {
		return fmt.Errorf(
			"engine binary %q is not reachable from this process's PATH: %w — a systemd user service starts with systemd's default PATH; pin an absolute <engine>.binary in the machine config or extend the unit's Environment=PATH",
			binary,
			err,
		)
	}
	return nil
}

// ChatServer is the tmux server of one chat.
type ChatServer struct {
	Socket string
	// ChatName is the chat's exact name, herdr.ChatNameOption's value; empty for an unnamed chat, whose window is
	// then called Unnamed, a word that names no chat (naming.LiveFallback).
	ChatName string
	Unnamed  string
	// ChatNameAutomatic says no user chose ChatName (a pool name, a branch's
	// default name): herdr.ChatNameAutoOption holds it too.
	ChatNameAutomatic bool
	Width             int
	Height            int
	// Tied ends the chat with the first terminal that shows it.
	Tied bool
}

// AdoptServer makes the tmux server crosschat started for one chat of pfm's a chat server: its session wears the
// socket's name, the one every door attaches to, the chat's name rides on it, the window has the detached size,
// and it carries pfmconfig.ChatServerOptions, the list name-sync converges live servers onto. pane is the chat's.
func (tmux TmuxAdopter) AdoptServer(ctx context.Context, spec ChatServer, pane string) error {
	steps := [][]string{{"rename-session", "-t", pane, spec.Socket}}
	switch {
	case spec.ChatName != "" && spec.ChatNameAutomatic:
		steps = append(steps, gather.AutomaticChatNameCommand(spec.Socket, spec.ChatName))
	case spec.ChatName != "":
		steps = append(steps, gather.ChatNameCommand(spec.Socket, spec.ChatName))
	}
	window := spec.Unnamed
	if spec.ChatName != "" {
		window = spec.ChatName
	}
	steps = append(steps, pfmtmux.Sequences([][]string{{"rename-window", "-t", pane, WindowName(window)}})...)
	// A resize pins the window to that size; the first terminal to attach sizes it again.
	steps = append(
		steps,
		[]string{"resize-window", "-t", pane, "-x", strconv.Itoa(spec.Width), "-y", strconv.Itoa(spec.Height)},
		[]string{"set-option", "-w", "-u", "-t", pane, "window-size"},
	)
	for _, step := range steps {
		if err := tmux.set(ctx, spec.Socket, step...); err != nil {
			return err
		}
	}
	if err := tmux.configure(ctx, spec.Socket); err != nil || !spec.Tied {
		return err
	}
	// Set while no terminal is attached, the option would end the session at once: it waits for the first one.
	// The hook joins those configure set.
	tied := "set-option -t " + spec.Socket + " destroy-unattached on"
	return tmux.set(ctx, spec.Socket, "if-shell", "-F", "-t", pane, "#{session_attached}", tied,
		"set-hook -ga client-attached '"+tied+"'")
}

// configure gives a chat server the fleet's options and the pfm theme.
func (tmux TmuxAdopter) configure(ctx context.Context, socket string) error {
	for _, options := range pfmtmux.Sequences(pfmconfig.ChatServerOptions(tmux.Titles, tmux.pfmBinary())) {
		if err := tmux.set(ctx, socket, options...); err != nil {
			return err
		}
	}
	tmux.themeBornServer(ctx, socket)
	return nil
}

func (tmux TmuxAdopter) set(ctx context.Context, socket string, arguments ...string) error {
	output, err := tmux.command(ctx, socket, arguments...).CombinedOutput()
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("configure chat server: %w", ctxErr)
	}
	return fmt.Errorf("configure chat server: %w: %s", err, output)
}

// themeBornServer puts the pfm theme on the server just adopted, when
// `pfm theme` has the sync on. The theme is cosmetic, so a failure is logged
// and the spawn stands: a chat must open even when its colours could not be set.
func (tmux TmuxAdopter) themeBornServer(ctx context.Context, socket string) {
	home, err := tmux.home()
	if err != nil {
		obs.Logger(ctx).Warn("tmux theme of a chat server skipped: no home", "socket", socket, "err", err)
		return
	}
	apply := tmux.applyTheme
	if apply == nil {
		apply = themesync.ApplyTmuxServer
	}
	if err := apply(ctx, themetmux.AtDir(tmux.TmuxDir), themesync.DefaultStateDir(home), socket); err != nil {
		obs.Logger(ctx).Warn("tmux theme of a chat server failed", "socket", socket, "err", err)
	}
}

// socket is the one tmux-addressing wrapper (internal/tmux.Socket).
func (tmux TmuxAdopter) socket() pfmtmux.Socket {
	return pfmtmux.Socket{Binary: tmux.Binary, Dir: tmux.TmuxDir}
}

func (tmux TmuxAdopter) command(
	ctx context.Context,
	socket string,
	arguments ...string,
) *pfmtmux.Cmd {
	return tmux.socket().Command(ctx, socket, arguments...)
}

// pfmBinary is the installed pfm launcher the chat server's client-attached
// hook runs, the same path every launch-time hook uses.
func (tmux TmuxAdopter) pfmBinary() string {
	home, err := tmux.home()
	if err != nil {
		return "pfm"
	}
	return filepath.Join(home, ".local", "bin", "pfm")
}

// home is the user's home directory the spawner's environment resolves.
func (tmux TmuxAdopter) home() (string, error) {
	env := tmux.Env
	if env == nil {
		env = paths.OSEnv{}
	}
	return paths.HomeFrom(env)
}
