package compose

import (
	"fmt"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// Kind identifies the action and visual treatment for a row.
type Kind uint8

const (
	LiveClaude Kind = iota + 1
	LiveCodex
	LiveSplit
	Agent
	ResumeClaude
	ResumeCodex
	NewClaude
	NewCodex
	// Booting is a chat still sitting at a startup prompt (folder trust, MCP
	// approval): its pane and process are live but its statusline has not
	// written a SID crumb yet, so no transcript identity exists to key an
	// ordinary live row on. Not hideable, not resumable: Enter attaches, and
	// ⌃X ends its pane by address alone, recording no kill, matching the
	// socket-only identity it carries.
	Booting
	// ResumeOpenCode is one indexed OpenCode session. Appended last ON PURPOSE:
	// Kind values are compared numerically in golden fixtures, so renumbering
	// an existing kind would silently rewrite every fixture row.
	ResumeOpenCode
	// NewOpenCode is appended for the same compatibility reason. It launches a
	// fresh OpenCode TUI in a fleet-owned ox socket.
	NewOpenCode
	// ProfessorUpdate is a cached, interactive-only release notice inserted by
	// cmd/pfm ahead of the merged new-chat row. It is deliberately not emitted
	// by Compose, so plain and TSV output retain their stable row contracts.
	ProfessorUpdate
	// ProfessorUpdateFailed is ProfessorUpdate's failure twin: the detached
	// update checker has been failing on every attempt instead of finding (or
	// ruling out) a release. It gets its own row for the same reason
	// ProfessorUpdate does — a stderr line printed before the interactive
	// picker takes the terminal is gone the instant the alt screen opens, and
	// a swallowed failure must never render identically to "no update
	// available". Never emitted by Compose either, for the same reason.
	ProfessorUpdateFailed
	// LiveOpenCode is a RUNNING OpenCode TUI on an ox- socket, detected from
	// the pane's own process tree (gather.DetectOpenCode) rather than read out
	// of the session store. Appended last for the same compatibility reason
	// ResumeOpenCode was. Before it existed, a running OpenCode chat could
	// only ever be listed as its own resume row — "resume-opencode", dead to
	// every chat verb, while its TUI sat there answering keystrokes.
	LiveOpenCode
	WorkbenchInvalid
	// The omp kinds, appended for the same compatibility reason: a running omp
	// chat on an om- socket (gather.DetectOMP), one indexed omp session, and a
	// fresh omp chat.
	LiveOMP
	ResumeOMP
	NewOMP
)

func (kind Kind) String() string {
	switch kind {
	case LiveClaude:
		return "live-claude"
	case LiveCodex:
		return "live-codex"
	case LiveSplit:
		return "live-split"
	case Agent:
		return "agent"
	case ResumeClaude:
		return "resume-claude"
	case ResumeCodex:
		return "resume-codex"
	case NewClaude:
		return "new-claude"
	case NewCodex:
		return "new-codex"
	case Booting:
		return "booting"
	case ResumeOpenCode:
		return "resume-opencode"
	case NewOpenCode:
		return "new-opencode"
	case ProfessorUpdate:
		return "professor-update"
	case ProfessorUpdateFailed:
		return "professor-update-failed"
	case LiveOpenCode:
		return "live-opencode"
	case WorkbenchInvalid:
		return "workbench-invalid"
	case LiveOMP:
		return "live-omp"
	case ResumeOMP:
		return "resume-omp"
	case NewOMP:
		return "new-omp"
	default:
		return "unknown"
	}
}

// IsResumable reports whether kind is a chat with no live seat, one Enter
// resumes.
func (kind Kind) IsResumable() bool {
	return kind == ResumeClaude || kind == ResumeCodex || kind == ResumeOpenCode || kind == ResumeOMP
}

// IsLiveSeat reports whether kind is a running primary chat seat.
func (kind Kind) IsLiveSeat() bool {
	return kind == LiveClaude || kind == LiveCodex || kind == LiveSplit ||
		kind == LiveOpenCode || kind == LiveOMP
}

// ResumeKindFor is the ONE demotion a live seat takes when it stops being
// live — its tmux server died under it (action.Executor.Open), its native
// seat is no longer live (SeatKindFor) or the picker deliberately killed it to reboot it
// (picker.rebootRow). The answer is the resumable kind of the seat's OWN
// engine: the if/else these three call sites each used to spell mapped
// everything that was not Codex onto ResumeClaude, so an OpenCode seat came
// back as somebody else's chat entirely. A non-live kind is returned
// unchanged — there is nothing to demote.
func ResumeKindFor(kind Kind) Kind {
	switch kind {
	case LiveCodex:
		return ResumeCodex
	case LiveOpenCode:
		return ResumeOpenCode
	case LiveOMP:
		return ResumeOMP
	case LiveClaude, LiveSplit:
		return ResumeClaude
	default:
		return kind
	}
}

// SeatKindFor is the ONE classification of a native seat's row by its state:
// kind while the seat is live, its resumable kind once it is not (lost,
// failed, ended), so no reader attaches a seat nothing runs in.
func SeatKindFor(kind Kind, state string) Kind {
	if state != seatLive {
		return ResumeKindFor(kind)
	}
	return kind
}

// IsAddressable reports whether kind has a live process or pane that chat
// verbs can address.
func (kind Kind) IsAddressable() bool {
	return kind.IsLiveSeat() || kind == Agent || kind == Booting
}

// EngineForKind reports the engine ID a row's kind belongs to —
// exported so a caller resolving an id against a compose pass (cmd/pfm's
// CLI kill) can vouch for the same engine the picker itself would.
func EngineForKind(kind Kind) pfmengine.ID {
	id, err := EngineForKindChecked(kind)
	if err != nil {
		return pfmengine.ID(kind.String())
	}
	return id
}

// EngineForKindChecked is the input-boundary form of EngineForKind. An
// unknown Kind is a named programming/data error, never an empty engine that
// drifts into MustLookup several hops later.
func EngineForKindChecked(kind Kind) (pfmengine.ID, error) {
	switch kind {
	case LiveCodex, ResumeCodex, NewCodex:
		return pfmengine.Codex, nil
	case LiveOpenCode, ResumeOpenCode, NewOpenCode:
		return pfmengine.OpenCode, nil
	case LiveOMP, ResumeOMP, NewOMP:
		return pfmengine.OMP, nil
	case LiveClaude, ResumeClaude, NewClaude, LiveSplit, Agent, Booting:
		return pfmengine.Claude, nil
	default:
		return "", fmt.Errorf("unknown compose kind %d", kind)
	}
}
