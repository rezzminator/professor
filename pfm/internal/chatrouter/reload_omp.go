// reload_omp.go: the reload of an omp chat, which the professor plugin carries out inside that omp.

package chatrouter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

const (
	ompReloadDial = 2 * time.Second
	// ompReloadAnswer outlasts the extension's trial start of the other account (TRIAL_MS).
	ompReloadAnswer = 60 * time.Second
)

// errOMPSilent is an omp chat whose reload extension listens on no socket.
var errOMPSilent = errors.New("the chat's omp has not loaded professor-professor.ts: type /reload in it, " +
	"after `pfm install` if that file is missing")

// OMPOrder is a reload in the terms of the professor plugin's omp/reload.ts: an account is its home too.
type OMPOrder struct {
	Account int      `json:"account,omitempty"`
	Home    string   `json:"home,omitempty"`
	Model   string   `json:"model,omitempty"`
	Effort  string   `json:"effort,omitempty"`
	Cache   string   `json:"cache,omitempty"`
	New     bool     `json:"new,omitempty"`
	Hide    bool     `json:"hide,omitempty"`
	Force   bool     `json:"force,omitempty"`
	Then    []string `json:"then,omitempty"`
	// Calling is an order from the chat's own shell, whose command has to end before the chat restarts.
	Calling bool `json:"calling,omitempty"`
}

// OMPOrder checks reload's values for omp and names the account's home.
func (verbs Verbs) OMPOrder(reload ReloadRequest) (OMPOrder, error) {
	order := OMPOrder{
		Account: reload.Account, Model: reload.Model, Cache: reload.Cache,
		New: reload.New, Hide: reload.Hide, Force: reload.Force, Then: reload.Then,
	}
	flags, err := verbs.launchFlags(engineName(pfmengine.OMP), reload)
	if err != nil {
		return OMPOrder{}, UsageError{err}
	}
	order.Home, _ = flags["home"].(string)
	order.Effort, _ = flags[flagEffort].(string)
	return order, nil
}

// ompReloadSocket is where the omp that shows session listens (listen in the professor plugin's omp/reload.ts).
func ompReloadSocket(values paths.Values, session string) string {
	return filepath.Join(values.Home, ".cache", "professor", "omp-"+session+".sock")
}

// reloadOMP hands the reload to the chat's own omp and returns what it answers: it has checked the account by then.
func (verbs Verbs) reloadOMP(ctx context.Context, row ChatRow, reload ReloadRequest) (string, error) {
	order, err := verbs.OMPOrder(reload)
	if err != nil {
		return "", err
	}
	if order.Calling = reload.Socket == ""; order.Calling {
		session := verbs.Env.Get(pfmengine.MustLookup(pfmengine.OMP).SessionEnv)
		if session != "" && session != row.SessionID {
			return "", errors.New("a sub-agent cannot reload the chat it works for: its main agent can")
		}
	}
	connection, err := deps.DialUnix(ctx, ompReloadSocket(verbs.Runtime.Paths, row.SessionID), ompReloadDial)
	// EINVAL is a path longer than a socket's may be, where omp cannot listen either.
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EINVAL) {
		return "", errOMPSilent
	}
	if err != nil {
		return "", fmt.Errorf("reach the omp of chat %s: %w", row.SessionID, err)
	}
	defer func() { _ = connection.Close() }()
	if err := connection.SetDeadline(clock.Wall().Add(ompReloadAnswer)); err != nil {
		return "", fmt.Errorf("bound the answer of chat %s: %w", row.SessionID, err)
	}
	if err := json.NewEncoder(connection).Encode(order); err != nil {
		return "", fmt.Errorf("ask chat %s to reload: %w", row.SessionID, err)
	}
	line, err := bufio.NewReader(connection).ReadBytes('\n')
	if err != nil {
		return "", fmt.Errorf("chat %s did not say whether it reloads: %w", row.SessionID, err)
	}
	var answer struct {
		Text    string `json:"text"`
		Refused bool   `json:"refused"`
	}
	if err := json.Unmarshal(line, &answer); err != nil {
		return "", fmt.Errorf("read the answer of chat %s: %w", row.SessionID, err)
	}
	if answer.Refused {
		return "", errors.New(answer.Text)
	}
	return answer.Text, nil
}

// OMPMoved records what session runs on since its omp restarted itself or changed its cache: the account of home,
// so pfm's lists show it and a later open goes there, and the cache choice, "" for none. hide is a conversation
// the lists show no more, "" for none.
func (verbs Verbs) OMPMoved(ctx context.Context, session, home, cache, hide string) error {
	values := verbs.Runtime.Paths
	account := verbs.Runtime.Config.OMPAccountOwningHome(home)
	var recorded error
	if account != 0 { // a home outside the roster is no account to show
		recorded = fleetdb.RecordLaunch(ctx, values, fleetdb.Launch{
			SessionID: session, Engine: pfmengine.OMP, Account: account,
			Cache1H: cache == "1h", Cache5M: cache == "5m",
		}, clock.Real.Now().Unix())
	}
	return errors.Join(recorded, verbs.LedgerKill(ctx, hide))
}
