// Package themesync is `pfm theme`: Claude Code's `theme` setting is the one
// source, derived into a Variant (or, for `auto`, two) and rendered
// into the native format of every surface the user looks at — pfm's per-chat
// tmux servers, Herdr's config, the pfm VS Code extension and omp — applied live,
// read back from each surface and stamped with one generation number so "in
// sync" is a fact the status matrix proves rather than a claim. The sync never
// writes a Claude file; only `pfm theme use` (UseTheme) sets the `theme` key of
// each account's settings.json, through the editor it is handed. Nothing here runs until `pfm theme on` writes the state
// file: every door other packages call is a no-op without it.
//
// clock.go: the time seams (flip latency, backup stamps) and the read of clock.Real at the call.
// tmux_restore.go: an off puts back each chat server's own tmux options from the priors the apply captured.
// vscode_pick.go: vscode-pick.json, the VS Code window whose Color Theme pick made a generation; the contract's pick.
// herdr_session.go: UseHerdrSessionTheme, a named Herdr session's theme of its own; its Herdr text and its window's contract entry.
// herdr_client.go: herdrClientStart, a session client's last start line in its log; herdrClientLogs, the logs a start appends to.
// herdr_server.go: herdrReloadServers, every Herdr server reloaded by its own socket, a session of its own while config.toml holds its text; a session server or client restarted since, by its socket stamp and client start line.
// follower_watch.go: followerWatchPaths, the files whose change runs the follower: Claude settings and themes dirs, the macOS preferences, each themed Herdr session's client log.
// omp.go: the omp surface: each omp home's themes/professor.json and the two theme slots of its config.yml that name it.
// omp_config.go: omp's theme slots, read from config.yml and written by omp's own `omp config`.
// omp_restore.go: an off gives each omp home back the slots, and the professor.json, it held before.
// omp_theme.go: the omp theme file, every colour token derived from the applied variant.
// omp_palette.go: the omp theme's colour arithmetic: quiet card tints, the thinking ramp, distinct agent names.
// herdr_table.go: HerdrTableSpan, where a Herdr config holds a table; the theme block and install's keys block both place through it.
package themesync

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
)

// Appearance is the resolved light/dark side a render uses.
type Appearance string

const (
	Dark  Appearance = "dark"
	Light Appearance = "light"
)

// StateColors are the five agent states, one hex each, identical on every
// surface that draws a state.
type StateColors struct {
	Blocked string `json:"blocked"`
	Working string `json:"working"`
	Done    string `json:"done"`
	Idle    string `json:"idle"`
	Unknown string `json:"unknown"`
}

// Variant is one side of a derived theme: the terminal colours (ANSI 0–15,
// background, foreground, cursor, selection), the UI roles the non-terminal
// surfaces draw with, and the state colours.
type Variant struct {
	Background          string      `json:"background"`
	Foreground          string      `json:"foreground"`
	Cursor              string      `json:"cursor"`
	SelectionBackground string      `json:"selectionBackground"`
	SelectionForeground string      `json:"selectionForeground"`
	Surface             string      `json:"surface"`
	Overlay             string      `json:"overlay"`
	Muted               string      `json:"muted"`
	Accent              string      `json:"accent"`
	Orange              string      `json:"orange"`
	ANSI                [16]string  `json:"ansi"`
	State               StateColors `json:"state"`
}

// Applied is the derived theme in force: the Claude `theme` value it came
// from and its Variant — for `auto` both sides, the dark one primary. It is
// persisted in state.json so a surface born later (a tmux server at spawn)
// renders it without reading the source. Pins are the profile's per-surface
// values, laid over what derive filled on both sides of an auto theme; they
// are part of Applied so a pin change counts as a changed theme.
type Applied struct {
	Value     string       `json:"value"`
	Title     string       `json:"title"`
	Auto      bool         `json:"auto,omitempty"`
	Side      Appearance   `json:"side"`
	Primary   Variant      `json:"primary"`
	Alternate *Variant     `json:"alternate,omitempty"`
	Pins      *SurfacePins `json:"pins,omitempty"`
}

// variant is the side a single-variant surface (tmux, VS Code, omp) draws: the
// light alternate of an auto theme under a light appearance, else the primary.
func (applied Applied) variant(appearance Appearance) Variant {
	if applied.Auto && appearance == Light && applied.Alternate != nil {
		return *applied.Alternate
	}
	return applied.Primary
}

// SourceInfo names the governing Claude account and the theme it set.
type SourceInfo struct {
	Account string     `json:"account"`
	Path    string     `json:"path"`
	Value   string     `json:"value"`
	Title   string     `json:"title"`
	Side    Appearance `json:"side"`
}

// Flip is the measured latency of the last source change: seconds from the
// source file's mtime (At) to each surface's apply, and to the VS Code
// extension's ack when it has acknowledged the generation. A nil offset is
// unmeasured; a pointer to zero is a measured apply within the clock's precision.
type Flip struct {
	At     string   `json:"at"`
	Source string   `json:"source"`
	Tmux   *float64 `json:"tmux,omitempty"`
	Herdr  *float64 `json:"herdr,omitempty"`
	VSCode *float64 `json:"vscode,omitempty"`
	Omp    *float64 `json:"omp,omitempty"`
	Ack    *float64 `json:"ack,omitempty"`
}

// Verdict is one surface's row in the sync matrix.
type Verdict string

const (
	VerdictApplied  Verdict = "APPLIED"
	VerdictInSync   Verdict = "IN-SYNC"
	VerdictPending  Verdict = "PENDING"
	VerdictDrift    Verdict = "DRIFT"
	VerdictAbsent   Verdict = "ABSENT"
	VerdictError    Verdict = "ERROR"
	VerdictRestored Verdict = "RESTORED"
	VerdictSource   Verdict = "SOURCE"
)

// AbsentCost names what the user goes without while surface is ABSENT, the
// line pfm theme status prints under its matrix; "" for a surface with none.
func AbsentCost(surface string) string {
	switch surface {
	case surfaceTmux:
		return "no pfm chat is open to recolour; the next one starts in this theme"
	case surfaceHerdr:
		return "Herdr panes keep Herdr's own colours"
	case surfaceVscode:
		return "VS Code keeps its own colour theme"
	case surfaceOmp:
		return "omp keeps its own themes"
	case surfaceFollower:
		return "a theme or appearance change made outside pfm is not followed"
	}
	return ""
}

// SurfaceResult is one surface's outcome: the generation the surface itself
// reads back (0 when it carries none), the file or socket it lives at, and a
// detail that names what was looked for when the verdict is ABSENT or what
// failed when it is ERROR or DRIFT.
type SurfaceResult struct {
	Surface    string  `json:"surface"`
	Verdict    Verdict `json:"verdict"`
	Generation int     `json:"generation"`
	Path       string  `json:"path"`
	Detail     string  `json:"detail"`
}

// Report is one on/sync/status/off run.
type Report struct {
	Enabled    bool        `json:"enabled"`
	Source     *SourceInfo `json:"source,omitempty"`
	Appearance Appearance  `json:"appearance"`
	Generation int         `json:"generation"`
	LastFlip   *Flip       `json:"lastFlip,omitempty"`
	// Changed says this run applied a surface; Servers counts the tmux
	// servers it reached. The quiet follower line is built from them.
	Changed  bool            `json:"-"`
	Servers  int             `json:"-"`
	Surfaces []SurfaceResult `json:"surfaces"`
}

// OK reports whether no surface is in DRIFT or ERROR.
func (report Report) OK() bool {
	for _, surface := range report.Surfaces {
		if surface.Verdict == VerdictDrift || surface.Verdict == VerdictError {
			return false
		}
	}
	return true
}

// ErrTmuxOptionUnset is what a TmuxServers Show wraps when tmux answered that
// the server holds no value for the option: the one read failure that means
// "unset". Any other failed read is a read that could not run.
var ErrTmuxOptionUnset = errors.New("tmux option unset")

// TmuxServers is the tmux seam: the live pfm chat servers, one global option
// read (an unset option wraps ErrTmuxOptionUnset), and an option-vector apply
// in config.ChatServerOptions' shape.
type TmuxServers interface {
	Sockets(ctx context.Context) ([]string, error)
	Show(ctx context.Context, socket, name string) (string, error)
	// ShowAll is Show over many names in one read: an unset option is absent.
	ShowAll(ctx context.Context, socket string, names []string) (map[string]string, error)
	Apply(ctx context.Context, socket string, options [][]string) error
}

// Env is everything a run touches, injectable for tests.
type Env struct {
	// Home is the user's home directory every surface path derives from.
	Home string
	// StateDir is DefaultStateDir(Home) unless a test points it elsewhere.
	StateDir string
	// PfmBinary is the pfm the herdr plugin runs and the follower requires;
	// the follower's macOS launch agent runs the stable launcher, which execs
	// ~/.local/bin/pfm (agentlauncher), and its systemd service elsewhere
	// runs PfmBinary itself.
	PfmBinary string
	// Runner runs defaults, herdr, omp, launchctl and systemctl.
	Runner deps.Runner
	// Tmux reaches pfm's chat servers.
	Tmux TmuxServers
	// LaunchdJob is the follower job label this process runs as (its
	// XPC_SERVICE_NAME: launchd sets it for the macOS agent, the Linux
	// follower's systemd service sets it to the same label), "" outside it.
	LaunchdJob string
	// Platform is the profile the run serves, nil meaning this host's:
	// darwinPlatform keeps its launch agent and ~/Library/Application Support
	// VS Code dirs, linuxPlatform a systemd user unit trio and the Linux VS
	// Code settings (paths.VSCodeSettingsCandidates).
	Platform *platform
	// Proc is the process table the vscode row looks for a running VS Code
	// in, nil meaning this host's own.
	Proc gather.ProcFS
}

// proc is the process table the run reads: Env.Proc, else this host's.
func (env Env) proc() gather.ProcFS {
	if env.Proc == nil {
		return gather.NewProcFS("")
	}
	return env.Proc
}

// FollowerLabel is the launchd job label of the follower's launch agent.
const FollowerLabel = followerLabel

// FollowerSurface is the report row naming the follower's launch agent.
const FollowerSurface = surfaceFollower

// tmuxStateName is the server option the agent-state hook sets and the
// theme's state-colour formats read; off unsets it with the theme's own.
const tmuxStateName = "@pfm-state"

// TmuxStateOption is the option vector the agent-state hook sets on its own
// server, which the theme's state-colour formats read.
func TmuxStateOption(state string) []string {
	return []string{"set-option", "-g", tmuxStateName, state}
}

// TmuxStateClear is the option vector a session end sets: the state unset, so
// a server that outlives its engine shows no agent state.
func TmuxStateClear() []string {
	return []string{"set-option", "-gu", tmuxStateName}
}

// DefaultStateDir is where the sync keeps its state, contract and backups.
func DefaultStateDir(home string) string {
	return filepath.Join(home, ".local", "state", "pfm", "theme")
}

// StateFileName is the sync's state file inside the state dir.
const StateFileName = "state.json"

// SyncOn reports whether a `pfm theme on` is in force. A state file that
// exists but cannot be read or parsed reports enabled, so a door errs on
// the side of running and surfacing the error rather than silently skipping.
func SyncOn(stateDir string) bool {
	content, err := os.ReadFile(filepath.Join(stateDir, StateFileName))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	var state struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(content, &state); err != nil {
		return true // load surfaces the parse error wherever a door actually runs
	}
	return state.Enabled
}

// RestorePending reports whether a `pfm theme off` still has work: the sync is
// on, an earlier off marked itself pending, or a user file the sync edited
// still holds its snapshot because that off failed to restore it (Off clears
// Enabled before it restores).
// Like SyncOn, a state file that cannot be read or parsed reports pending.
func RestorePending(stateDir string) bool {
	state, found, err := stateStore{dir: stateDir}.load()
	if err != nil {
		return true // the off this gates surfaces the error
	}
	if found &&
		(state.Enabled || state.OffPending || state.Herdr != nil || len(state.VSCode) > 0 || len(state.Omp) > 0) {
		return true
	}
	pending, err := VSCodePendingRestores(stateDir)
	return err != nil || len(pending) > 0
}
