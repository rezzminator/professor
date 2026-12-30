package chatrouter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// storedChat is `crosschat status --json`: what pfm needs to start a chat again.
type storedChat struct {
	Address   string `json:"address"`
	ChatID    string `json:"chat_id"`
	SessionID string `json:"session_id"`
	Engine    string `json:"engine"`
	Name      string `json:"name"`
	Unnamed   bool   `json:"unnamed"` // Name is made up: shown, never made the chat's title
	State     string `json:"state"`
	Model     string `json:"model"`
	Directory string `json:"directory"`
	Terminal  string `json:"terminal"`
	Home      string `json:"home"`
	KilledAt  int64  `json:"killed_at"`
}

func (verbs Verbs) stored(ctx context.Context, server *conn, target string) (storedChat, pfmengine.ID, error) {
	var row storedChat
	answer, err := verbs.request(ctx, server, "status", target, nil, map[string]any{flagJSON: true}, codeNotRunning)
	if err != nil {
		return row, "", err
	}
	if len(answer.JSON) == 0 {
		return row, "", refuseChat(answer, target)
	}
	if err := json.Unmarshal(answer.JSON, &row); err != nil {
		return row, "", fmt.Errorf("read crosschat status --json: %w", err)
	}
	engine, err := pfmengine.Parse(row.Engine)
	return row, engine, err
}

// LaunchedAs is the account a chat runs under: its launch record's, else the one whose home crosschat holds the
// chat in, 0 when neither names one; and the record's cache choice (fleetdb.Launch.CacheChoice), nil without a
// record. An error is a record that could not be read, beside what its home says.
func (verbs Verbs) LaunchedAs(
	ctx context.Context, engine pfmengine.ID, session, home string,
) (account int, cache1H *bool, err error) {
	launches, err := fleetdb.OpenLaunches(ctx, verbs.Runtime.Paths)
	if err == nil {
		var launch fleetdb.Launch
		launch, err = launches.LaunchFor(ctx, session)
		if err == nil {
			account, cache1H = launch.Account, launch.CacheChoice()
		} else if errors.Is(err, fleetdb.ErrNoLaunch) {
			err = nil
		}
		err = errors.Join(err, launches.Close())
	}
	if account != 0 {
		return account, cache1H, err
	}
	switch engine {
	case pfmengine.Codex:
		account = verbs.Runtime.Config.CodexAccountOwningHome(home)
	case pfmengine.OMP:
		account = verbs.Runtime.Config.OMPAccountOwningHome(home)
	default:
		account = verbs.Runtime.Config.AccountOwningConfigDir(home)
	}
	return account, cache1H, err
}

// BranchRequest is a fork of the session Parent, its account and folder already chosen.
type BranchRequest struct {
	LaunchInput
	Terminal Terminal
}

// Parent is the chat a branch forks: its engine, model and home, as crosschat holds them.
func (verbs Verbs) Parent(ctx context.Context, session string) (model, home string, err error) {
	server, err := verbs.connect(ctx)
	if err != nil {
		return "", "", err
	}
	defer server.close()
	row, _, err := verbs.stored(ctx, server, session)
	return row.Model, row.Home, err
}

// Branch starts a new chat whose first session is a fork of request.BranchOf.
func (verbs Verbs) Branch(ctx context.Context, request BranchRequest) (Born, error) {
	var born Born
	request.LaunchInput.Terminal, request.Resumed = request.Terminal.Choice.Backend, true
	space, label, err := verbs.birthSpace(ctx, &request.Terminal.Choice, request.Directory, request.Space)
	if err != nil {
		fmt.Fprintf(verbs.Warnings, "pfm chat branch: %v\n", err)
	}
	request.Space = space
	if born.Launch, err = verbs.launch(request.LaunchInput); err != nil {
		return born, err
	}
	flags := born.Launch.flags()
	delete(flags, keyModel) // the fork keeps its parent's model and effort
	delete(flags, flagEffort)
	flags[flagJSON], flags["name"], flags["directory"] = true, request.Name, request.Directory
	flags["terminal"] = request.Terminal.Choice.Backend
	if label != "" {
		flags["space"] = label
	}
	server, err := verbs.connectAt(ctx, request.Terminal)
	if err != nil {
		return born, err
	}
	defer server.close()
	parent, err := verbs.resolved(ctx, server, request.BranchOf)
	if err != nil {
		return born, err
	}
	flags[keyChat] = parent.address()
	answer, err := act(ctx, server, launchRequest("branch", flags, nil, born.Launch.Args), request.BranchOf)
	if err != nil {
		return born, err
	}
	row, err := readLaunched(answer)
	born.Address, born.ChatID, born.Seat = row.Address, row.ChatID, verbs.seat(ctx, row.Terminal)
	return born, err
}

// BranchLine is a branch's answer: the fork of parent, the place it was given and how to open it. In Herdr the
// fork's own pane records its seat after crosschat answered, so pfm ls may not list it yet: it is starting.
func (born Born) BranchLine(engine pfmengine.ID, parent, name, model string) string {
	if born.Seat.Backend == spawn.BackendHerdr {
		return fmt.Sprintf(
			"Branched %s… as %q into Herdr pane %s (socket %s) — starting; open it with pfm chat open %q.",
			parent,
			name,
			born.Seat.Pane,
			born.Seat.SocketPath,
			name,
		)
	}
	on := ""
	if model != "" && engine == pfmengine.Claude {
		on = " on " + model
	}
	return fmt.Sprintf(
		"Branched %s… as %q%s into detached socket %s — waiting in pfm ls; open later with pfm chat open %q.",
		parent,
		name,
		on,
		filepath.Base(born.Seat.SocketPath),
		name,
	)
}
