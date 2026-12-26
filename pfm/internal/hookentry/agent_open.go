package hookentry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/rezzminator/professor/pfm/internal/agentopen"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cli"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// AgentOpen is deliberately absent from operator help. It is what the picker runs in the person's terminal for a
// Claude daemon agent, not a user command. An agent its router cannot open is resumed anew on --account.
func AgentOpen(args []string, stderr io.Writer, runtime config.Runtime) int {
	return agentOpenWith(args, stderr, runtime, paths.OSEnv{}, deps.RealRunner{})
}

func agentOpenWith(args []string, stderr io.Writer, runtime config.Runtime, env paths.Env, runner deps.Runner) int {
	flags := cli.NewFlagSet(
		"internal agent-open",
		"usage: pfm internal agent-open --id id --cwd path [--config path] [--cache 1h|5m] [--account N]",
		stderr,
	)
	id := flags.String("id", "", "session id")
	cwd := flags.String("cwd", "", "project directory")
	configDir := flags.String("config", "", "owning Claude config directory")
	cache := flags.String("cache", "", "cache duration: 1h or 5m")
	account := flags.Int("account", 0, "account a refused agent is resumed on, 0 the primary")
	if code, ok := cli.ParseFlags(flags, args); !ok {
		return code
	}
	if flags.NArg() != 0 || *id == "" || *cwd == "" {
		flags.Usage()
		return 2
	}
	if *cache != "" && *cache != "1h" && *cache != "5m" {
		flags.Usage()
		return 2
	}
	ctx, resolved := launchContext(), runtime.Paths
	primary, primaryErr := fleet.PrimaryAccountOrImplicit(resolved, runtime.Config)
	if primaryErr != nil {
		fmt.Fprintf(
			stderr,
			"pfm internal agent-open: read primary account: %v; account %d stands in\n",
			primaryErr,
			primary,
		)
	}
	if *account == 0 {
		*account = primary
	}
	accounts := make([]agentopen.Account, 0, len(runtime.Config.Accounts))
	for _, account := range runtime.Config.Accounts {
		accounts = append(accounts, agentopen.Account{ID: account.ID, ConfigDir: account.ConfigDir})
	}
	// Opened only when a lookup misses, to follow continued Claude sessions.
	var index *store.Store
	defer func() {
		if index != nil {
			if err := index.Close(); err != nil {
				fmt.Fprintf(stderr, "pfm internal agent-open: close transcript index: %v\n", err)
			}
		}
	}()
	continuationTail := func(ctx context.Context, session string) (string, error) {
		if index == nil {
			opened, err := store.Open(store.WithWarningWriter(stderr))
			if err != nil {
				return "", fmt.Errorf("open transcript index: %w", err)
			}
			index = opened
		}
		return index.ContinuationTail(ctx, session)
	}
	commands := agentopen.ExecCommands{
		Home: resolved.Home, Machine: runtime.Config, Stdout: os.Stdout, Stderr: stderr,
		Runner: runner, Verbs: chatrouter.NewVerbs(&runtime, runner, env, stderr), Exec: LaunchExec,
	}
	opener := agentopen.New(agentopen.Dependencies{
		SIDDir:           resolved.SIDDir,
		Home:             resolved.Home,
		Accounts:         accounts,
		ClaudeBinary:     runtime.Config.Claude.Binary,
		Commands:         commands,
		Processes:        agentopen.RealProcesses{Root: resolved.ProcRoot},
		Tmux:             agentopen.RealTmux{Dir: resolved.TmuxDir, Stderr: stderr},
		Stderr:           stderr,
		ContinuationTail: continuationTail,
	})
	cache1H := runtime.Config.EffectiveClaude(primary).Cache1H
	if *cache != "" {
		cache1H = *cache == "1h"
	}
	if err := opener.Open(ctx, agentopen.Request{
		ID: *id, CWD: *cwd, OwningConfig: *configDir, PrimaryAccount: primary,
		Cache1H: cache1H,
	}); err != nil {
		var outside *agentopen.OutsidePFMError
		if errors.As(err, &outside) {
			fmt.Fprintln(stderr, outside.Error())
		} else {
			fmt.Fprintf(stderr, "pfm internal agent-open: %v\n", err)
		}
		fmt.Fprintln(stderr, "\nagent router failed — resuming fresh:")
		home, err := runtime.Config.RosterHome(engine.Claude, *account)
		if err == nil {
			err = commands.Resume(ctx, home, *cwd, *id, cache1H)
		}
		if err != nil {
			fmt.Fprintf(stderr, "pfm internal agent-open: %v\n", err)
			return 1
		}
	}
	return 0
}
