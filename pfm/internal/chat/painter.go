package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/herdr/paint"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// PaintHerdrIndicators is paint.Indicators reading chats through this package.
func PaintHerdrIndicators(ctx context.Context, socket, lockDir string, stderr io.Writer) error {
	return paint.Indicators(ctx, socket, lockDir, stderr, paint.Host{
		Inspector: func(runtime *pfmconfig.Runtime) paint.Inspector { return NewSeatInspector(runtime) },
		Screen:    painterScreen,
		Scan:      painterScan,
	})
}

// painterScreen reads a chat's visible screen through the call engine.
func painterScreen(runtime *pfmconfig.Runtime) (func(context.Context, headless.Chat) (string, error), error) {
	calls, err := NewCallEngine(runtime)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, chat headless.Chat) (string, error) {
		return calls.CaptureScreen(ctx, call.Target{
			Backend: chat.Backend, SeatID: chat.SeatID, SocketPath: chat.Socket,
			Pane: chat.Pane, Engine: string(chat.Engine),
		})
	}, nil
}

// painterScan is scanFleetRows without the OpenCode windows no seat owns: those
// are the painter's own to read and paint.
func painterScan(
	ctx context.Context, database *store.Store, warn io.Writer, runtime *pfmconfig.Runtime,
) (paint.FleetScan, error) {
	scan, err := scanFleetRows(ctx, database, warn, runtime)
	scan.Rows = slices.DeleteFunc(scan.Rows, func(row compose.Row) bool {
		chat := headless.FromRow(row)
		return HandStarted(chat) && chat.Engine == pfmengine.OpenCode
	})
	return paint.FleetScan{Rows: scan.Rows, Unreadable: scan.Unreadable}, err
}

// realHerdrProbe is the probe on the host's own environment, tmux and Herdr
// sockets and process table (under values' proc root, the Claude binary being
// what a chat's pane runs); every failed lookup is also written to warn.
func realHerdrProbe(warn io.Writer, values paths.Values, claudeBinary string) herdr.Probe {
	proc := gather.NewProcFS(values.ProcRoot)
	return herdr.Probe{
		Getenv:     paths.OSEnv{}.Get,
		LookPath:   deps.RealRunner{}.LookPath,
		Tmux:       gather.TmuxRead,
		ServerGone: func(err error) bool { return errors.Is(err, gather.ErrServerGone) },
		Call:       herdr.Call,
		Environ:    proc.Environ,
		Hookless:   hooklessLaunch(warn, proc, claudeBinary),
		Warn:       warn,
	}
}

// hooklessLaunch reads, from the argv of the Claude process in a seat's tmux
// pane, whether the chat was launched without the Herdr reporter hooks, as the
// spawn audit reads a launch payload: known is false when no pane process is
// Claude, its argv cannot be read or parsed, its settings are file-backed, or
// it is a resumed argv with no payload — the original launch is then
// unverified and nothing is guessed. A pane process whose argv cannot be read,
// or a Claude argv that cannot be parsed, is written to warn.
func hooklessLaunch(warn io.Writer, proc gather.ProcFS, claudeBinary string) func(herdr.Seat) (hookless, known bool) {
	return func(seat herdr.Seat) (hookless, known bool) {
		for _, pid := range seat.PanePIDs {
			argv, err := proc.Cmdline(pid)
			if err != nil {
				_, _ = fmt.Fprintf(
					warn,
					"pfm chat ls: herdr hookless read of seat %s: argv of pid %d: %v\n",
					seat.Name,
					pid,
					err,
				)
				continue
			}
			if !gather.IsClaudeCommand(argv, claudeBinary) {
				continue
			}
			parsed, err := claudelaunch.Parse(argv)
			if err == nil && len(parsed.Warnings) > 0 {
				// A payload Parse could not read may hold the hooks: unverified, never hookless.
				err = errors.New(strings.Join(parsed.Warnings, "; "))
			}
			if err != nil {
				_, _ = fmt.Fprintf(
					warn,
					"pfm chat ls: herdr hookless read of seat %s: parse launch of pid %d: %v\n",
					seat.Name,
					pid,
					err,
				)
				return false, false
			}
			if parsed.SettingsFile != "" ||
				((parsed.Resumed || parsed.Resume != "") && parsed.Settings == nil) {
				return false, false
			}
			for _, hook := range parsed.Hooks {
				if strings.HasPrefix(hook.Name, herdrHookPrefix) {
					return false, true
				}
			}
			return true, true
		}
		return false, false
	}
}
