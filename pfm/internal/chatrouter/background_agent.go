package chatrouter

import (
	"cmp"
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// backgroundAgent reports whether a running chat with no terminal is a Claude background agent: Claude's own daemon
// runs it, and its hooks reported it to crosschat as they do any chat. Asked at the open alone, of Claude's process
// records. When they cannot be read crosschat's refusal stands, with the cause beside it.
func (verbs Verbs) backgroundAgent(engine pfmengine.ID, row storedChat) bool {
	if engine != pfmengine.Claude || row.State == stateEnded || row.Terminal != "" || row.Home == "" {
		return false
	}
	runs, err := gather.RunsBackgroundJob(gather.NewProcFS(verbs.Runtime.Paths.ProcRoot), row.Home, row.SessionID)
	if err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm chat open: is %s a background agent: %v\n", row.Address, err)
	}
	return runs
}

// openAgent gives opened the agent opener's line, on the account and cache chosen, else the primary's.
func (verbs Verbs) openAgent(ctx context.Context, opened *Opened, row storedChat, under Under) error {
	runtime := verbs.Runtime
	account := under.Account
	if account == 0 {
		var err error
		if account, err = fleet.PrimaryAccount(runtime.Paths, runtime.Config); err != nil {
			return err
		}
	}
	cache1H := runtime.Config.EffectiveClaude(account).Cache1H
	line, relocated, err := verbs.OpenAgent(ctx, compose.Row{
		Kind: compose.Agent, ID: row.SessionID, Name: row.Name, CWD: row.Directory, ConfigDir: row.Home,
	}, account, *cmp.Or(under.Cache1H, &cache1H), verbs.Warnings)
	if err != nil {
		return err
	}
	opened.line = line
	if relocated != "" {
		opened.Warnings = append(opened.Warnings, relocated)
	}
	return nil
}
