// Package herdr integrates pfm chats with the Herdr terminal multiplexer
// (https://herdr.dev). Tmux chats and native Codex/OpenCode report lifecycle
// state, session metadata and resume commands under the stable pfm source; end
// releases the report and clears pfm's title. A native Claude pane Herdr
// detects is Herdr's own: its screen detection reads the state and its bundled
// Claude integration (integration.go) reports the session. Outside Herdr
// nothing here runs. A pane's processes are what Herdr's pane.process_info
// names (foreground.go). Whether Herdr resumes a restored pane's agent itself
// is restore.go's. A caller that waits out a slow
// Herdr past the short exchange bound marks its context with patient.go. Whether a server runs at a socket is server.go's. The nudge
// that makes a socket's blinker re-read its tabs, and the mark that hands a replaced painter's tabs to its successor, are nudge.go's; which tabs a
// tick reconciles from its tab observations is indicators_tab_observations.go's,
// and the pane reads a tab is painted from are tab_panes.go's. The name a tab
// is labelled with, less the emoji a tab bar draws wrong, is tab_base.go's.
// Which plugins Herdr's registry lists, and whether a command's text says no
// server is up, is plugin_registry.go's. The requests publishing a pane's
// agent state, session and release render in wire_report.go. The label of
// the workspace a pane sits in now is pane_workspace.go's. The Claude
// agent-detection override that keeps a plugin reload from ringing Herdr is
// reload_rule.go's. Which of a reporter log's torn lines count against a time
// window is errlog_read.go's. What a chat's tmux server knows of its Herdr
// clients is presence_tmux.go's. The tokens of the sidebar's state marks and chat
// counts, and the patch between two sets of them, are indicators_tokens.go's.
package herdr

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Source is the integration identity pfm reports under. Herdr's own
// integrations use the `herdr:` prefix; pfm must never start with it.
const Source = "pfm"

// ClaudeSource is Herdr's own Claude identity: its bundled Claude integration
// reports a session under it, and an older pfm build reported a detected
// native Claude's state under it, which hookentry.ReleaseNativeClaudeReports
// releases, republishing the session there.
const ClaudeSource = "herdr:claude"

// ReportDeadline bounds one reporter run, from its first tmux call through its
// error log. EngineKillTimeout is the kill timer an engine (Codex's handler
// timeout, the OpenCode plugin's) sets on a reporter: past the deadline by a
// margin for the reporter's start-up and its payload read, so a reporter that
// ran out of time still logs its error before the kill.
const (
	ReportDeadline    = 3 * time.Second
	EngineKillTimeout = 5 * time.Second
)

// Herdr's environment contract: a process inside a Herdr pane carries these.
const (
	EnvMarker    = "HERDR_ENV"
	EnvPane      = "HERDR_PANE_ID"
	EnvSocket    = "HERDR_SOCKET_PATH"
	EnvBin       = "HERDR_BIN_PATH"
	EnvWorkspace = "HERDR_WORKSPACE_ID"
	EnvTab       = "HERDR_TAB_ID"
)

// The tmux names a reporter hook resolves its pane through.
const (
	EnvTmux     = "TMUX"
	EnvTmuxPane = "TMUX_PANE"
)

// Env lists the Herdr variables a pfm chat tmux server copies from each
// attaching client into the session environment (tmux update-environment), so
// the reporter finds the pane of the CURRENT attach, never the one that
// created the server.
func Env() []string { return []string{EnvMarker, EnvPane, EnvSocket, EnvBin} }

// PaneEnv includes all pane identity, not only the bridge update keys.
func PaneEnv() []string { return append(Env(), EnvWorkspace, EnvTab) }

// StripPane returns environ without the Herdr names: a child that is no chat
// bound to the parent's pane never reports as it.
func StripPane(environ []string) []string { return without(environ, PaneEnv()) }

// StripReporter returns environ without the Herdr names and the tmux pane
// names: a child that can fire a reporter hook finds its pane through either.
func StripReporter(environ []string) []string {
	return without(environ, append(PaneEnv(), EnvTmux, EnvTmuxPane))
}

func without(environ, names []string) []string {
	kept := make([]string, 0, len(environ))
	for _, entry := range environ {
		if name, _, _ := strings.Cut(entry, "="); !slices.Contains(names, name) {
			kept = append(kept, entry)
		}
	}
	return kept
}

// Event is one verb of `pfm internal herdr-state`.
type Event string

const (
	// EventStart is a session beginning or switching in place: session/restore
	// metadata, plus idle only on transports whose state pfm owns.
	EventStart Event = "start"
	// EventWorking is a turn running.
	EventWorking Event = "working"
	// EventBlocked is the agent waiting on the user, with a message.
	EventBlocked Event = "blocked"
	// EventIdle is the agent ready for input.
	EventIdle Event = "idle"
	// Claude lifecycle hooks name the agent whose membership changed.
	EventAgentStart Event = "agent-start"
	EventAgentStop  Event = "agent-stop"
	// EventEnd is the user quitting: the pane is released.
	EventEnd Event = "end"
	// EventNotification carries a Claude Notification payload and maps by its
	// notification_type.
	EventNotification Event = "notification"
	// EventAttach registers the tmux client that just attached from a Herdr
	// pane and re-reports the stored state to that pane.
	EventAttach Event = "attach"
	// EventSync re-binds the registered tmux clients whose Herdr pane moved; a
	// client never registered is left alone, since the session environment it
	// would read holds the Herdr variables of the last client that attached.
	EventSync Event = "sync"
	// EventTitle carries a chat title changed inside OpenCode ({"session_id",
	// "title"}); the reporter renames the pane's window and re-sends the name.
	EventTitle Event = "title"
	// EventDetach releases the pane of a registered tmux client that detached.
	EventDetach Event = "detach"
)

// FiredByTmux reports whether a tmux hook fires the verb: it carries no engine
// payload, and no nested engine can have sent it.
func (event Event) FiredByTmux() bool {
	switch event {
	case EventAttach, EventSync, EventDetach, EventName:
		return true
	}
	return false
}

// Events lists every verb the entry accepts.
func Events() []Event {
	return []Event{
		EventStart, EventWorking, EventBlocked, EventIdle, EventEnd, EventNotification,
		EventAttach, EventSync, EventDetach, EventName, EventTitle, EventAgentStart, EventAgentStop,
	}
}

// State is a Herdr agent state.
type State string

const (
	StateIdle    State = "idle"
	StateWorking State = "working"
	StateBlocked State = "blocked"
)

// Label is the agent name Herdr shows for an engine: the engine's own long
// name (claude, codex, opencode).
func Label(id pfmengine.ID) string { return pfmengine.MustLookup(id).LongName }

// HookCommand is the command line every engine's hook runs for one event.
func HookCommand(binary string, id pfmengine.ID, event Event) string {
	return binary + " internal herdr-state --engine " + Label(id) + " " + string(event)
}

// Herdr's resume_argv limits.
const (
	maxResumeArgs  = 64
	maxResumeBytes = 8 << 10
	// ResumeCommand is the first word of the resume command: a plain name on
	// PATH, never a path.
	ResumeCommand = "pfm"
)

// ResumeArgv is the command Herdr runs after a server restart to reopen a
// chat: `pfm chat open {session id}`. It enforces Herdr's rules before the
// request leaves: a plain command word, no apostrophe or control character in
// any word, at most 64 words and 8 KiB.
func ResumeArgv(sessionID string) ([]string, error) {
	argv := []string{ResumeCommand, "chat", "open", sessionID}
	if sessionID == "" {
		return nil, fmt.Errorf("resume_argv: empty session id")
	}
	total := 0
	for _, word := range argv {
		if strings.ContainsRune(word, '\'') {
			return nil, fmt.Errorf("resume_argv: word %q holds an apostrophe, which Herdr refuses", word)
		}
		for _, r := range word {
			if unicode.IsControl(r) {
				return nil, fmt.Errorf("resume_argv: word %q holds control character %U, which Herdr refuses", word, r)
			}
		}
		if !utf8.ValidString(word) {
			return nil, fmt.Errorf("resume_argv: word %q is not valid UTF-8", word)
		}
		total += len(word)
	}
	if len(argv) > maxResumeArgs || total > maxResumeBytes {
		return nil, fmt.Errorf(
			"resume_argv: %d words, %d bytes exceed Herdr's %d words and %d bytes",
			len(argv),
			total,
			maxResumeArgs,
			maxResumeBytes,
		)
	}
	if strings.ContainsRune(argv[0], '/') {
		return nil, fmt.Errorf("resume_argv: first word %q is a path, Herdr wants a plain command name", argv[0])
	}
	return argv, nil
}
