package chatrouter

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/place"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// SpaceUsage is the usage line of `pfm chat space` and of the typed /pfm:space the command-intercept hook runs.
const SpaceUsage = "usage: pfm chat space [name]"

// Space moves the calling chat into the space name, a Herdr workspace labelled so, and records it, so that
// every later start of the chat is born there; "" clears the space and returns the chat to its folder's
// place. A view that shows the chat follows it. It returns the line that says where the chat now sits.
func (verbs Verbs) Space(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("the space name %q must be one printable line", name)
	}
	if name == place.HomeLabel {
		return "", fmt.Errorf("the space name %q is home's place; pick another", name)
	}
	server, err := verbs.connect(ctx)
	if err != nil {
		return "", err
	}
	defer server.close()
	answer, err := server.ask(ctx, newRequest("whoami", map[string]any{flagJSON: true}))
	if err != nil {
		return "", err
	}
	if answer.Exit != 0 {
		return "", fmt.Errorf("identify the calling chat: %s", failureLine(answer.Text))
	}
	var row storedChat
	if err := json.Unmarshal(answer.JSON, &row); err != nil {
		return "", fmt.Errorf("read crosschat whoami --json: %w", err)
	}
	session := row.SessionID
	if session == "" || strings.HasPrefix(session, pendingID) {
		session = row.ChatID // what the chat's launcher keeps it by until its engine names a session
	}
	state := fleetdb.OpenSharedState(ctx, verbs.Runtime.Paths)
	if err := errors.Join(state.SetSpace(ctx, session, name, clock.Real.Now().Unix()), state.Close()); err != nil {
		return "", fmt.Errorf("record the space: %w", err)
	}
	seat := seatOf(row.Terminal)
	if seat.Backend != spawn.BackendHerdr {
		return notInHerdrSpaceLine(name), nil
	}
	label, line := name, fmt.Sprintf("chat is in space %q, Herdr workspace %q", name, name)
	if name == "" {
		places, err := verbs.Places(ctx, verbs.Runtime)
		if err != nil {
			return "", fmt.Errorf("the space is cleared; scan the fleet to place the chat: %w", err)
		}
		if label = places.Of(row.Directory, session).Label; label == "" {
			return "chat space cleared: its folder files under no place, so the chat stays where it sits", nil
		}
		line = fmt.Sprintf("chat space cleared: the chat is back in its folder place, Herdr workspace %q", label)
	}
	return verbs.moveTo(ctx, server, row, label, name, line)
}

// moveTo moves the chat's window into the workspace label. The move is one commit span (deps.BeginCommit): a
// prompt hook's deadline applies before it starts, and a started move runs to its end.
func (verbs Verbs) moveTo(
	ctx context.Context, server *conn, row storedChat, label, name, line string,
) (string, error) {
	seat := seatOf(row.Terminal)
	followed, err := verbs.Focused(ctx, seat.SocketPath, seat.Pane)
	if err != nil {
		return "", fmt.Errorf("space %q is recorded; read Herdr's focus before the move: %w", name, err)
	}
	end, ok := deps.BeginCommit(ctx)
	if !ok {
		return "", fmt.Errorf("space %q is recorded; the deadline passed before Herdr moved the chat, "+
			"so the next placement of the chat moves it", name)
	}
	defer end()
	ctx = context.WithoutCancel(ctx)
	if _, err := act(
		ctx,
		server,
		newRequest("space", map[string]any{keyChat: row.ChatID}, label),
		row.Address,
	); err != nil {
		return "", fmt.Errorf("space %q is recorded; Herdr did not move the chat: %w", name, err)
	}
	if !followed {
		return line, nil
	}
	router, err := LocateCrosschat(verbs.Env, verbs.Runner)
	if err == nil {
		_, err = verbs.display(
			ctx,
			router,
			newRequest("switch", map[string]any{flagJSON: true}, row.ChatID),
			row.Address,
		)
	}
	if err != nil {
		return "", fmt.Errorf("the chat moved to Herdr workspace %q, but the view did not follow: %w", label, err)
	}
	return line + "; the view moved with it", nil
}

// notInHerdrSpaceLine words a space change for a chat no Herdr holds: nothing
// moved, the picker's rail files the chat by it.
func notInHerdrSpaceLine(name string) string {
	if name == "" {
		return "chat space cleared: the chat is not in Herdr, so nothing moved; the picker files it by its folder"
	}
	return fmt.Sprintf("chat space %q recorded: the chat is not in Herdr, so nothing moved; "+
		"the picker files it under %q", name, name)
}

// birthSpace is the space a chat born in Herdr is chosen or inherits, "" for none, and the workspace it is born in: that
// space's, else the one of its folder's place. "" leaves the workspace to crosschat, which files by folder too.
func (verbs Verbs) birthSpace(
	ctx context.Context, choice *spawn.BackendChoice, directory, chosen string,
) (space, label string, err error) {
	if choice.Backend != spawn.BackendHerdr {
		return chosen, "", nil
	}
	space, places, err := spawn.InheritedSpace(ctx, verbs.Runtime.Paths, choice, chosen)
	if err != nil || places == nil {
		return "", "", err
	}
	return space, cmp.Or(space, places.Of(directory, "").Label), nil
}
