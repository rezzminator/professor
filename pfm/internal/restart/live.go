package restart

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/servicemanager"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// liveFleet is the real chat roster: the fleet scan, crosschat's end and reload
// through the verb layer, and the chat doors that judge and verify a Herdr
// chat's restore.
type liveFleet struct {
	runtime config.Runtime
	warn    io.Writer
	verbs   chatrouter.Verbs
}

func (fleet liveFleet) Live(ctx context.Context) ([]headless.Chat, map[string]string, error) {
	scan, err := pfmchat.ScanRows(ctx, fleet.warn, &fleet.runtime)
	if err != nil {
		return nil, nil, err
	}
	return restartChats(scan.Rows), scan.Unreadable, nil
}

// restartChats are the chats of rows a restart ends and brings back.
func restartChats(rows []compose.Row) []headless.Chat {
	var chats []headless.Chat
	for index := range rows {
		row := rows[index]
		// The shared addressable set, minus an agent row: restart ends chats, never an agent it did not start.
		// Nor a chat in the user's own OpenCode window, which no seat ends or brings back.
		if chat := headless.FromRow(row); row.Kind.IsAddressable() && row.Kind != compose.Agent &&
			!pfmchat.HandStarted(chat) {
			chats = append(chats, chat)
		}
	}
	return chats
}

// End ends chat; a Herdr chat stays listed and opens again with the launch settings it had.
func (fleet liveFleet) End(ctx context.Context, chat headless.Chat) error {
	address := chat.ID
	if address == "" {
		var err error
		if address, err = chatrouter.FoundAddress(chat, fleet.runtime.Paths); err != nil {
			return err
		}
	}
	return pfmchat.EndForRestart(ctx, chat, fleet.runtime.Paths, func(ctx context.Context) error {
		_, err := fleet.verbs.End(ctx, address)
		return err
	})
}

// terminalSocket is the socket path crosschat names chat's terminal server by.
func (fleet liveFleet) terminalSocket(chat headless.Chat) (string, error) {
	if chat.Backend == spawn.BackendHerdr {
		return chat.Socket, nil
	}
	socket, err := fleet.runtime.Paths.SocketUnder(chat.Socket)
	if err != nil {
		return "", fmt.Errorf("address pane %s: %w", chat.Pane, err)
	}
	return socket, nil
}

func (fleet liveFleet) Reload(ctx context.Context, chat headless.Chat) error {
	socket, err := fleet.terminalSocket(chat)
	if err != nil {
		return err
	}
	_, err = fleet.verbs.Reload(ctx, chatrouter.ReloadRequest{Socket: socket, Pane: chat.Pane, Force: true})
	return err
}

func (fleet liveFleet) PanePID(ctx context.Context, chat headless.Chat) (int, error) {
	socket, err := fleet.terminalSocket(chat)
	if err != nil {
		return 0, err
	}
	panes, err := fleet.verbs.Panes(ctx, socket)
	if err != nil {
		return 0, err
	}
	pane, found := panes[chat.Pane]
	if !found {
		return 0, fmt.Errorf("pane %s is gone", chat.Pane)
	}
	return pane.PID, nil
}

func (fleet liveFleet) Restorable(ctx context.Context, chat headless.Chat) (string, pfmchat.RestartSeatHost, error) {
	return pfmchat.RestartRestorable(ctx, chat, fleet.runtime.Paths)
}

func (fleet liveFleet) Back(
	ctx context.Context,
	chat headless.Chat,
	socket string,
	before pfmchat.RestartSeatHost,
) (bool, string, error) {
	return pfmchat.RestartBack(ctx, chat, socket, before, fleet.runtime.Paths, clock.Real)
}

// LiveDeps is the host's real doors for one restart.
func LiveDeps(runtime config.Runtime, warn io.Writer, spare []int, launchedFrom chatAddress) Deps {
	runner := obs.Runner(deps.RealRunner{})
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintf(warn, "pfm restart: resolve this binary (pfm processes are matched by name only): %v\n", err)
	}
	services := nativeServiceManager(
		servicemanager.Native(),
		runner,
		clock.Real,
		runtime.Paths.Home,
		servicemanager.UID(),
	)
	dependencies := Deps{
		Runner:  runner,
		Procs:   gather.NewProcFS(runtime.Paths.ProcRoot),
		Kernel:  gather.NativeKernel(),
		Probe:   gather.ProbeProcess,
		Install: gather.InstallAt(runtime.Paths.Home),
		Clock:   clock.Real,
		Fleet: liveFleet{
			runtime: runtime, warn: warn, verbs: chatrouter.NewVerbs(&runtime, runner, paths.OSEnv{}, warn),
		},
		Services:     services,
		Self:         os.Getpid(),
		EffectiveUID: uint32(os.Geteuid()),
		Spare:        spare,
		Executable:   executable,
		ConfigPath:   runtime.Config.Path,
		HerdrBinary:  (paths.OSEnv{}).Get(herdr.EnvBin),
		LaunchedFrom: launchedFrom,
		LogDir:       restartLogDir(runtime.Paths),
		Env:          restartWorkerEnv(os.Environ()),
		ResumeOnRestore: func() (bool, error) {
			return herdr.ResumeOnRestore(paths.OSEnv{})
		},
	}
	if config.MCPServerEnabled(runtime.Config, config.MCPServerChat) {
		address := "127.0.0.1:" + strconv.Itoa(runtime.Config.MCP.HTTP.Port)
		dependencies.DaemonProbe = func(context.Context) error {
			_, err := mcpserv.ProbeDaemon(address)
			return err
		}
	}
	return dependencies
}
