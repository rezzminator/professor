// Package chat is the verb layer: one operation on one chat, reachable from
// the CLI, the MCP server, the picker and the daemon as a typed call — never
// as argv into package main. A verb takes a typed request and returns a typed
// result, or an error whose kind each surface maps onto its own contract: a
// *TargetError wrapping ErrUnknownChat when nothing answers to the target,
// ErrNoTranscript and ErrNoAnswer when the chat exists but has nothing to
// read, and any other error when a step could not run.
//
// Files, one line each:
//   - target.go resolves a target to a chat, and scans the fleet's rows.
//   - index_store.go opens the store those verbs, ls and status read, or the one a test hands in, and scans it.
//   - verbs.go is the Verbs bundle the surfaces call.
//   - doors.go holds the verbs' request and result types and decides each outcome both doors answer.
//   - liststate.go names the state word a listed chat shows at both ls doors.
//   - status.go and status_pane.go inspect a seat.
//   - seat_inspector.go reads one seat, carrying each transcript read from one poll to the next.
//   - list.go selects and presents the rows of `chat ls`.
//   - find.go searches transcripts.
//   - names.go resolves a chat's name; workbench_name.go reserves workbench names.
//   - open.go dispatches a Claude daemon agent's row; restored.go resumes a restored pane on crosschat;
//     kill_server.go exits and kills chats; restart_end.go ends one for pfm restart, its seat kept for a later open.
//   - continued_session.go finds the session a continued conversation now runs under.
//   - schedule_seen.go clears a chat's unseen-schedule flag, for an open and for the picker's dismiss.
//   - restored_resume.go rebinds a dead native seat to the Herdr pane whose `claude --resume` resumes it,
//     and resumes a restored pane's own seat when Herdr's saved line names an older conversation.
//   - native_launch.go renders the run a dead native seat relaunches with from the current config: its
//     resume, or a fresh start for a chat never prompted.
//   - native_never_prompted.go answers whether a native chat has a conversation its engine can resume.
//   - restored_restart.go judges for pfm restart whether a Herdr chat's seat can resume and whether it is live again.
//   - end_tmux.go ends a tmux chat's server, only while its pane is the server's sole pane, and clears its handles.
//   - killoutcome.go words a kill's outcome; keys.go types the keys-send failures.
//   - birth.go and birth_caller.go carry the caller's identity; state.go records a verb's outcome.
//   - call_engine.go builds the call engine and the comms recorder.
//   - loss_note.go reads a seat's durable loss note from its transcript.
//   - painter.go hands herdr/paint the chat reads its indicator painter takes.
//   - opencode_window.go reaches an OpenCode chat in the Herdr window its user opened by hand, for every door.
//   - herdr_name.go and herdr_name_sync.go name Herdr tabs.
package chat

import (
	"context"

	"github.com/rezzminator/professor/pfm/internal/headless"
)

type resolvedSelfKey struct{}

// WithResolvedSelf binds an immutable, request-local caller seat. A shared MCP
// daemon uses it to resolve self without consulting process-global identity.
func WithResolvedSelf(ctx context.Context, self headless.Chat) context.Context {
	return context.WithValue(ctx, resolvedSelfKey{}, self)
}

// ScopedSelf returns the exact request-local caller seat, when one was bound.
func ScopedSelf(ctx context.Context) (headless.Chat, bool) {
	if ctx == nil {
		return headless.Chat{}, false
	}
	self, ok := ctx.Value(resolvedSelfKey{}).(headless.Chat)
	return self, ok
}
