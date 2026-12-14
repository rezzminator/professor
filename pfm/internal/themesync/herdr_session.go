package themesync

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// herdrSessionNames are the named sessions with a theme of their own, sorted.
func (s *session) herdrSessionNames() []string {
	return slices.Sorted(maps.Keys(s.state.HerdrSessions))
}

// herdrSessionPick is a named Herdr session's theme of its own: the value,
// its derived theme, and the VS Code window scope whose pick it was ("" for a
// typed `pfm theme use --herdr-session`). A window scope names one session at
// most: the window's latest pick.
type herdrSessionPick struct {
	Value   string  `json:"value"`
	Scope   string  `json:"scope,omitempty"`
	Applied Applied `json:"applied"`
	// Served is the session server's socket stamp (herdrSocketStamp) at its
	// last reload with this theme: a server started since binds a new socket
	// and reads config.toml's shared block, so a stamp that differs makes the
	// reload due again.
	Served string `json:"served,omitempty"`
	// Client is the session client's last start line (herdrClientStart) at
	// that reload, "" while that client had not attached: a client started
	// since reads config.toml's shared block.
	Client string `json:"client,omitempty"`
}

// vscodeWindowContract is one window's own theme: herdr_session.go.
type vscodeWindowContract struct {
	HerdrSession string            `json:"herdrSession"`
	Palette      string            `json:"palette"`
	Title        string            `json:"title"`
	Mode         string            `json:"mode"`
	Appearance   string            `json:"appearance"`
	Colors       map[string]string `json:"colors"`
	Chrome       map[string]string `json:"chrome"`
}

// errSyncOff refuses a session's theme while the sync is off: nothing would
// paint it, and the accounts' theme is not the one to change.
var errSyncOff = errors.New("theme sync is off: run pfm theme on, then pick again")

// UseHerdrSessionTheme is `pfm theme use {name} --herdr-session {session}`:
// the named Herdr session gets theme name of its own, every other session and
// every Claude account keep theirs. It writes no account settings.json; it
// records the pick (consuming the VS Code window's pending pick of the same
// value as its scope), makes a new generation and converges every surface,
// which reloads that session's server with its own Herdr block.
func UseHerdrSessionTheme(
	ctx context.Context,
	env Env,
	name, session string,
) (result UseResult, report Report, err error) {
	if session == "" || session == "." || session == ".." || strings.ContainsAny(session, `/\`) {
		return UseResult{}, Report{}, fmt.Errorf("herdr session %q: not a session name", session)
	}
	scan, err := scanThemes(env)
	if err != nil {
		return UseResult{}, Report{}, err
	}
	choice, err := chooseByName(scan.choices, name)
	if err != nil {
		return UseResult{}, Report{}, err
	}
	result = UseResult{Value: choice.Value, Written: []string{}, Refused: []ThemeListError{}}
	// The theme file is read from the first account holding it, as `use` would write it there.
	index := slices.IndexFunc(scan.paths, func(path string) bool {
		return choice.Kind != KindCustom || themeFileProblem(filepath.Dir(path), choice.Name) == ""
	})
	if index < 0 {
		return result, Report{}, fmt.Errorf("no account themes dir holds theme %s", choice.Value)
	}
	theme, err := resolveValue(choice.Value, filepath.Dir(scan.paths[index]))
	if err != nil {
		return result, Report{}, err
	}
	profile, err := profilePins(env.Home, choice.Value)
	if err != nil {
		return result, Report{}, err
	}
	theme.Applied.Pins = profile.pins
	store, release, err := beginActive(env)
	if errors.Is(err, errInert) {
		return result, Report{}, errSyncOff
	}
	if err != nil {
		return result, Report{}, err
	}
	defer func() { err = errors.Join(err, release()) }()
	state, _, err := store.load()
	if err != nil {
		return result, Report{}, err
	}
	if !state.Enabled {
		return result, Report{}, errSyncOff
	}
	scope, err := takeVSCodePickOf(store.dir, choice.Value)
	if err != nil {
		return result, Report{}, err
	}
	state.HerdrSessions = maps.Clone(state.HerdrSessions)
	if state.HerdrSessions == nil {
		state.HerdrSessions = map[string]herdrSessionPick{}
	}
	state.clearWindowScope(scope)
	state.HerdrSessions[session] = herdrSessionPick{Value: choice.Value, Scope: scope, Applied: theme.Applied}
	// A new generation only the picking window paints (none for a typed use).
	state.Generation++
	state.VSCodePick = scope
	if err := store.save(state); err != nil {
		return result, Report{}, err
	}
	report, err = converge(ctx, env, store, state, convergeForce)
	return result, report, err
}

// herdrSessionContents are the Herdr config texts of each session with a
// theme of its own: shared, the config as written for every other session,
// with that session's block and sidebar hues in place of the shared ones.
func (s *session) herdrSessionContents(shared string) (map[string]string, error) {
	own := map[string]string{}
	for name := range s.state.HerdrSessions {
		pick := s.state.HerdrSessions[name]
		content, _ := herdrReplace(shared, herdrRender(pick.Applied, s.state.Generation))
		content, _, err := herdrRowsStyled(content, herdrHues(pick.Applied, s.state.Appearance))
		if err != nil {
			return nil, fmt.Errorf("herdr session %s: %w", name, err)
		}
		own[name] = content
	}
	return own, nil
}

// clearWindowScope returns a window's sessions to the shared theme's window
// set: a pick from that window, devbox-wide (takeVSCodePick) or for another session, leaves each
// session's Herdr theme where it is but paints no window with it any more.
func (state *themeState) clearWindowScope(scope string) {
	for name := range state.HerdrSessions {
		if pick := state.HerdrSessions[name]; scope != "" && pick.Scope == scope {
			pick.Scope = ""
			state.HerdrSessions[name] = pick
		}
	}
}
