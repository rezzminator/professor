package action

import (
	"cmp"
	"context"
	"io"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/workbench"
)

// Route is the legacy picker action letter.
type Route byte

const (
	NewClaude    Route = 'N'
	NewCodex     Route = 'C'
	NewOpenCode  Route = 'P'
	Live         Route = 'L'
	Agent        Route = 'A'
	ResumeClaude Route = 'R'
	ResumeCodex  Route = 'X'
	// ResumeOpenCode takes the next free letter; 'O' reads as OpenCode.
	ResumeOpenCode Route = 'O'
)

// Request is every value needed to synthesize and prepare one selected row.
type Request struct {
	Row compose.Row
	// Persona is the owning workbench's launch persona; zero outside a workbench.
	Persona workbench.Persona
	// LaunchName is the pfm name a fresh Claude chat is born with; empty leaves it unnamed.
	LaunchName string
	// OpenCodePlugin is the staged seat plugin an OpenCode persona launch loads.
	OpenCodePlugin string
	// OpenCodeHerdrPlugin is the staged Herdr reporter plugin every OpenCode
	// launch loads, persona or not; empty loads none.
	OpenCodeHerdrPlugin string
	// OpenCodeFleetPrompt is the composed fleet prompt an OpenCode persona launch
	// removes, empty when no clone is recorded.
	OpenCodeFleetPrompt string
	// OpenCodePromptChannel is launch policy text, never the initial user prompt.
	OpenCodePromptChannel string
	// Prompt is optional initial work for a fresh engine picker row. Resume and
	// live routes reject/ignore no hidden input: cmd/pfm uses it only for the
	// explicit Professor-update banner.
	Prompt         string
	PrimaryAccount int
	Cache1H        bool
	Home           string
	FreshSocket    string
	CurrentTMUX    string
	Config         pfmconfig.Config
	// Detached opens for a caller with no terminal (the MCP daemon, a
	// schedule's wake): no eval line, no attach, never a birth in place.
	Detached bool
	// FreshStart: a ResumeClaude row starts anew under its id (--session-id), never prompted.
	FreshStart bool
}

// OpenResult is what Executor.Open hands back: the eval line a terminal
// caller dispatches, and for a caller with no terminal the chat's display
// name, the socket it now lives on, and whether it was already live or was
// just started.
type OpenResult struct {
	// Line is the sole eval line of an interactive open; empty for a
	// detached one, and for a self-switch by design.
	Line   string
	Name   string
	Socket string
	State  string
	// Detail is one sentence about how the chat was opened that the caller
	// could not otherwise see: where a Herdr birth lives, or that a resumable
	// row whose recorded directory has disappeared was opened somewhere else
	// instead (written by whoever prepared the Request, who knows the
	// substitution was made). A caller with no terminal never looks at the
	// chat it started, so a difference like that rides back in the result.
	Detail string
	// Pane is the Herdr pane a detached open left the chat in, the one a
	// caller focuses to show it; empty on every other backend.
	Pane string
	// Warnings are what a detached caller must be told about the chat it
	// opened: it opened anyway. They ride the result because the caller has
	// no terminal to print them on.
	Warnings []string
}

// ChatServer is a detached server that must exist before its attach line is
// emitted. The executor creates it through spawn.TmuxSpawner.NewSession, the
// one chat-server creator, so a picker-born chat carries the same server
// options as every other door's.
type ChatServer struct {
	Socket string
	CWD    string
	// Window is the name the chat's window is born with: the engine's short
	// name until name-sync converges it onto the chat's own name.
	Window string
	Run    string
	// Titles is the resolved tmux.titles policy Synthesize read off the
	// machine config. NIL is the default (pfm owns the terminal title), never
	// "off": a plan built without a config keeps today's behaviour instead of
	// silently handing the title to the host.
	Titles *pfmconfig.TmuxTitles
}

// Plan contains the pure run string and the one eval line. Line never carries
// a trailing newline; the CLI writer owns the sole terminating newline.
type Plan struct {
	SeatRun    *fleetdb.SeatRun
	Route      Route
	Run        string
	Line       string
	ChatServer *ChatServer
	Record     *fleetdb.Launch
	// Warnings are what the person opening the chat must be told: the chat
	// opens anyway. The executor prints them on its stderr.
	Warnings []string
}

// Pane is the tmux state needed by solo and self-switch.
type ActionPane struct {
	PaneID         string
	TTY            string
	SessionName    string
	WindowName     string
	WindowIndex    int
	CurrentCommand string
}

// TmuxClient contains only action mutations and prerequisite probes.
type TmuxClient interface {
	ListPanes(ctx context.Context, socket string) ([]ActionPane, error)
	ServerState(ctx context.Context, socket string) (gather.ServerState, error)
	KillPane(ctx context.Context, socket, paneID string) error
	KillServer(ctx context.Context, socket string) error
	SetWindowSizeLatest(ctx context.Context, socket string) error
	SelectWindow(ctx context.Context, socket string, windowIndex int) error
	CreateChatServer(ctx context.Context, server ChatServer) error
	// LaunchPane reads a freshly created server's pane for the launch watch.
	// An error is a pane that could not be read; ServerState tells a gone
	// server from an unreadable pane.
	LaunchPane(ctx context.Context, socket string) (LaunchPaneState, error)
	// SetRemainOnExit keeps (on) or releases (off) the pane of a server's
	// session after its process exits.
	SetRemainOnExit(ctx context.Context, socket string, on bool) error
}

// LaunchPaneState is a freshly created server's pane as the launch watch
// reads it: its screen, its foreground command, its terminal (pts/N, the TTY
// a Process on it carries), and whether its process exited.
type LaunchPaneState struct {
	Screen  string
	Command string
	TTY     string
	Dead    bool
}

// Process is one candidate for _cc_solo's stray-Claude sweep, read with the
// identity a signal needs. Unidentified says why the table could not read its
// start time and owner; such a process is matched but never signalled.
type Process struct {
	PID          int
	Start        uint64
	UID          uint32
	Argv         []string
	Executable   string
	TTY          string
	Unidentified error
}

// Identity is the process generation the scan saw.
func (process Process) Identity() gather.Identity {
	return gather.Identity{
		PID: process.PID, Start: process.Start, UID: process.UID,
		Argv: process.Argv, Executable: process.Executable,
	}
}

// ProcessTable supplies process snapshots and TERM without exposing /proc to
// the action core. Terminate goes through gather's signal door: it sends
// nothing to a process that is no longer the target's identity.
type ProcessTable interface {
	Processes(ctx context.Context, argvMatches func(argv []string) bool) ([]Process, error)
	Terminate(target gather.Target) (gather.Outcome, error)
}

// CommandRunner invokes the unchanged satellite argv contracts.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) error
}

// Dependencies replace every effect boundary in jailed tests.
type Dependencies struct {
	// Place is the request's one placement of a birth (chat's placeChat):
	// door names the asking door, requested the configured chat.backend. A
	// nil Place births every chat in tmux.
	Place            func(ctx context.Context, door, requested string) (spawn.BackendChoice, error)
	Tmux             TmuxClient
	Processes        ProcessTable
	Gate             Gate
	Runner           CommandRunner
	Stderr           io.Writer
	EngineSyncRunner deps.Runner // runs PersonaMirror's engine-sync child; nil is the real one
	// Clock runs the launch watch's polls and their deadlines; nil is
	// clock.Real, read at each call.
	Clock clock.Clock
	// Heal repairs a Codex thread's history projection before it is resumed,
	// reporting in one line what it repaired and nothing when there was nothing
	// to repair. It is injected, not imported: the repair reads Codex's own
	// SQLite stores, and action must stay free of the store layer. Nil skips it.
	Heal HealFunc
}

// HealFunc is the pre-resume Codex projection repair.
type HealFunc func(ctx context.Context, threadID string) string

// Executor performs preparations and returns the only line the caller may
// write to stdout.
type Executor struct {
	place      func(ctx context.Context, door, requested string) (spawn.BackendChoice, error)
	tmux       TmuxClient
	processes  ProcessTable
	gate       Gate
	runner     CommandRunner
	stderr     io.Writer
	sidDir     string
	heal       HealFunc
	engineSync deps.Runner
	clock      clock.Clock // nil is clock.Real, read at each launch-watch call
}

// launchClock is the launch watch's clock: clock.Real, read at the call, unless
// Dependencies.Clock set one.
func (executor *Executor) launchClock() clock.Clock { return cmp.Or(executor.clock, clock.Real) }
