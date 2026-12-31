package chatrouter

import (
	"context"
	"errors"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ReloadRequest is `pfm chat reload`: a zero field keeps what the chat runs with.
type ReloadRequest struct {
	// Socket and Pane name the chat by its terminal server's socket path; "" is the calling chat.
	Socket, Pane  string
	Account       int
	Cache         string // 1h or 5m
	Model, Effort string
	Then          []string
	New, Hide     bool
	Force         bool
	Typed         bool // typed in the chat itself, whose input may show a parked draft again
}

// UsageError is a value of the request the chat's engine or roster does not take.
type UsageError struct{ error }

func (err UsageError) Unwrap() error { return err.error }

// Reload restarts the chat in its place once its turn ends and returns the receipt: crosschat's, or for an omp
// chat on a screen its own extension's (reloadOMP).
func (verbs Verbs) Reload(ctx context.Context, reload ReloadRequest) (string, error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return "", err
	}
	defer server.close()
	row, err := verbs.reloadTarget(ctx, server, reload)
	if err != nil {
		return "", err
	}
	if row.Engine == engineName(pfmengine.OMP) {
		receipt, err := verbs.reloadOMP(ctx, row, reload)
		// A window that is neither tmux's nor Herdr's has no terminal either, so only a silent socket tells
		// a chat without a screen, which crosschat drives.
		if row.Terminal != "" || !errors.Is(err, errOMPSilent) {
			return receipt, err
		}
	}
	flags, err := verbs.launchFlags(row.Engine, reload)
	if err != nil {
		return "", UsageError{err}
	}
	if row.ChatID != "" {
		flags[keyChat] = row.ChatID
	}
	for name, on := range map[string]bool{flagNew: reload.New, flagHide: reload.Hide, "force": reload.Force, "typed": reload.Typed} {
		if on {
			flags[name] = true
		}
	}
	if len(reload.Then) > 0 {
		flags["then"] = reload.Then
	}
	request := newRequest("reload", flags)
	if reload.Account != 0 && row.Engine != engineName(pfmengine.OpenCode) {
		if request, err = verbs.onAccount(ctx, row, reload, flags); err != nil {
			return "", err
		}
	}
	if reload.New {
		// pfm's stored rows name the old session: moved now, crosschat carries them to the new chat.
		_ = verbs.moveSchedules(ctx, server) // what stayed behind is already named
	}
	answer, err := server.ask(ctx, request)
	if err != nil {
		return "", err
	}
	if answer.Exit != 0 {
		return "", errors.New(failureLine(answer.Text))
	}
	return "reload scheduled in place (" + answer.Text + ")", nil
}

// reloadTarget is the chat to reload: the one of the named terminal, else the caller, whose engine is
// asked for only when a value depends on it.
func (verbs Verbs) reloadTarget(ctx context.Context, server *conn, reload ReloadRequest) (ChatRow, error) {
	if reload.Socket != "" {
		rows, err := verbs.inTerminal(ctx, server, reload.Socket, reload.Pane)
		switch {
		case err != nil:
			return ChatRow{}, err
		case len(rows) == 0:
			return ChatRow{}, fmt.Errorf("no live chat on %s %s", reload.Socket, reload.Pane)
		case len(rows) > 1:
			return ChatRow{}, fmt.Errorf("%s has multiple chats — run reload inside the chat instead", reload.Socket)
		}
		return rows[0], nil
	}
	answer, err := server.ask(ctx, newRequest("whoami", map[string]any{flagJSON: true}))
	if err != nil {
		return ChatRow{}, err
	}
	if answer.Exit != 0 {
		return ChatRow{}, fmt.Errorf("couldn't identify this chat: %s", failureLine(answer.Text))
	}
	return readRow(answer.JSON)
}

// onAccount is the reload that moves a chat to another account: that account's whole launch line, so no
// settings overlay, environment or launch record of the old one stays behind. The chat keeps its own model,
// effort and cache unless asked otherwise.
func (verbs Verbs) onAccount(
	ctx context.Context, row ChatRow, reload ReloadRequest, asked map[string]any,
) (Request, error) {
	engine, err := pfmengine.Parse(row.Engine)
	if err != nil {
		return Request{}, err
	}
	var cache1H *bool
	if reload.Cache != "" {
		long := reload.Cache == "1h"
		cache1H = &long
	} else if cache1H, err = verbs.launchedCache(ctx, row.SessionID); err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm chat reload: the chat's cache setting is unknown, "+
			"so account %d's own applies: %v\n", reload.Account, err)
	}
	name := row.Name
	if row.Unnamed {
		name = ""
	}
	launch, err := verbs.ResumedLaunch(
		engine, reload.Account, cache1H, row.Directory, name, seatOf(row.Terminal).Backend,
	)
	if err != nil {
		return Request{}, err
	}
	launchnotice.Print(verbs.Warnings, "pfm chat reload", launch.Warnings)
	flags := launch.reloadFlags()
	delete(flags, keyModel)
	delete(flags, flagEffort)
	for name, value := range asked {
		if name != flagEnv && name != "home" { // the launch line carries both
			flags[name] = value
		}
	}
	return launchRequest("reload", flags, nil, launch.Args), nil
}

// launchedCache is the cache choice of the conversation's launch record, nil without one.
func (verbs Verbs) launchedCache(ctx context.Context, session string) (cache1H *bool, returnErr error) {
	if session == "" {
		return nil, nil
	}
	launches, err := fleetdb.OpenLaunches(ctx, verbs.Runtime.Paths)
	if err != nil {
		return nil, err
	}
	defer func() { returnErr = errors.Join(returnErr, launches.Close()) }()
	launch, err := launches.LaunchFor(ctx, session)
	if errors.Is(err, fleetdb.ErrNoLaunch) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return launch.CacheChoice(), nil
}

// launchFlags are a request's launch values in crosschat's general terms: an account is its engine home,
// a cache mode an environment entry, a Codex tier its model id.
func (verbs Verbs) launchFlags(engineName string, reload ReloadRequest) (map[string]any, error) {
	flags := map[string]any{}
	engine, err := pfmengine.Parse(engineName)
	if err != nil {
		return nil, err
	}
	machine := verbs.Runtime.Config
	if reload.Account != 0 {
		home, err := machine.RosterHome(engine, reload.Account)
		if err != nil {
			return nil, err
		}
		flags["home"] = home
	}
	if env := cacheEnv(engine, reload.Cache); env != nil {
		flags[flagEnv] = env
	}
	model, effort := reload.Model, reload.Effort
	switch engine {
	case pfmengine.Claude:
		effort, err = action.ClaudeEffort(effort)
	case pfmengine.Codex:
		if effort, err = action.CodexEffort(effort); err == nil {
			home := verbs.Runtime.Paths.Home
			model, err = pfmengine.CodexModel(model, home, paths.CodexHome(home))
		}
	case pfmengine.OMP:
		effort, err = action.OMPEffort(effort)
	}
	if err != nil {
		return nil, err
	}
	if model != "" {
		flags[keyModel] = model
	}
	if effort != "" {
		flags[flagEffort] = effort
	}
	return flags, nil
}

// cacheEnv is a cache mode as crosschat's --env takes it, for an engine that offers one.
func cacheEnv(engine pfmengine.ID, ttl string) []string {
	switch {
	case ttl == "" || !pfmengine.OffersCache(engine):
		return nil
	case engine == pfmengine.OMP:
		return []string{action.OMPCacheEnv(ttl == "1h")}
	}
	return []string{claudelaunch.PromptCacheEnv(ttl)}
}
