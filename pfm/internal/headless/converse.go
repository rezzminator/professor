package headless

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// ErrAwaitTimeout ends a wait that ran out of patience. It is not a failure of
// the chat, which may still be working, so the partial Turn is returned with
// it; Turn.Delivered says whether the message was seen to arrive.
var ErrAwaitTimeout = errors.New("the chat did not answer in time")

// ErrTrustDialog ends a wait on a live chat needing the user's folder-trust
// decision. Callers wrap it with the pane address and the manual remedy.
var ErrTrustDialog = errors.New("blocked at Claude Code's folder-trust dialog")

// Turn is one exchange: what the chat did after a message was delivered to it.
// Field names are a contract — a consumer scripts against them.
type Turn struct {
	Name string `json:"name"`
	// Delivered is the PROOF the message reached the model: the engine's own
	// transcript carries a new human turn. A launch prompt that was typed but
	// never submitted leaves this false — the failure this whole type exists
	// to make impossible to miss.
	Delivered bool   `json:"delivered"`
	Answer    string `json:"answer,omitempty"`
	Engine    string `json:"engine,omitempty"`
	State     string `json:"state"`
	Tools     int    `json:"tools,omitempty"`
	// Superseded says a SECOND human turn landed while this one was waiting —
	// somebody else spoke to the chat. The answer below is the newest one, but
	// it may be answering their question, not yours.
	Superseded bool `json:"superseded,omitempty"`
	// Error is the kind of the API error the newest answer IS — Claude's
	// synthetic API-error message, Codex's errored task_complete — so a
	// refused turn never reads as a reply. Empty for a real answer.
	Error         string   `json:"error,omitempty"`
	Trace         []string `json:"trace,omitempty"`
	WaitedSeconds float64  `json:"waited_seconds"`
	// Offset is the transcript frontier this turn ended on, so a caller
	// holding a conversation open can wait for the NEXT answer from here.
	Offset int64 `json:"-"`
}

// Refused distinguishes a model-server refusal from an answer, including
// a final refusal recorded just before its seat exited.
func (turn Turn) Refused(err error) bool {
	return turn.Error != "" && (err == nil || errors.Is(err, ErrChatGone))
}

func waitForNextPoll(ctx context.Context, timerClock clock.Clock, duration time.Duration) error {
	if timerClock == nil {
		timerClock = clock.Real
	}
	timer := timerClock.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C():
		return nil
	}
}

// AwaitOptions bounds one wait.
type AwaitOptions struct {
	// Offset is the frontier recorded before the message was sent (Frontier):
	// transcript bytes, or the count of an OpenCode session's messages.
	Offset int64
	// OffsetMessages are the ids of the OpenCode messages already there.
	OffsetMessages []string
	// Timeout is the whole wait. Zero waits until the chat answers or dies.
	Timeout time.Duration
	// Poll is the sampling cadence.
	Poll time.Duration
	// Settle is how long the transcript must stay quiet after the assistant
	// speaks before the answer counts as finished. A model that says "let me
	// look" and then reaches for a tool has not answered yet, and returning
	// its preamble as the answer is the two-way equivalent of hanging up mid
	// sentence.
	Settle time.Duration
	// StopOnDelivery returns as soon as the human turn lands, without waiting
	// for the answer — the proof `run` needs that a prompt was really sent.
	StopOnDelivery bool
	// StopOnReply returns as soon as the chat writes anything back — an
	// answer, a tool call or an API error — without waiting for the turn to
	// finish: the proof `run` needs that a delivered prompt was not refused
	// by the model server. A reply that is an API error returns with
	// State error and Turn.Error naming its kind.
	StopOnReply bool
	// Grace is how long a chat that resolves to NOTHING is treated as still
	// arriving rather than gone. A seat spawned a moment ago is not in the
	// index yet, and calling it dead is the wrong answer to "did my prompt
	// land". Zero refuses an unknown chat immediately, which is right for a
	// chat the caller already resolved.
	Grace time.Duration
	// OpenCodeRoots are the OpenCode stores an OpenCode chat's session is read
	// from; without them its answer is never seen.
	OpenCodeRoots []string
	// Look reads the live chat's state and screen: while its prompt has not
	// arrived, to end the wait on a start held by a dialog (ErrStartHeld), and
	// once at the timeout, whose error then says what it showed. Nil never looks.
	Look func(context.Context, Chat) (StartLook, error)
	// Progress receives one condensed line per new entry as it is written.
	Progress io.Writer
	// ResolveEvery is how often the chat is looked up again, which is how a
	// dead seat is noticed. It is deliberately slower than Poll: the lookup is
	// a fleet-wide scan, the transcript read is one file.
	ResolveEvery time.Duration
	Now          func() time.Time
	Clock        clock.Clock
}

func (options AwaitOptions) orDefaults() AwaitOptions {
	if options.Poll <= 0 {
		options.Poll = 500 * time.Millisecond
	}
	if options.Settle <= 0 {
		options.Settle = 3 * time.Second
	}
	if options.ResolveEvery <= 0 {
		options.ResolveEvery = 3 * time.Second
	}
	if options.Now == nil {
		if options.Clock == nil {
			options.Clock = clock.Real
		}
		options.Now = options.Clock.Now
	} else if options.Clock == nil {
		options.Clock = clock.Real
	}
	return options
}

// Await follows a chat's transcript from a recorded frontier until it has
// answered, and reports what it said.
//
// It reads the FILE, never the pane: an answer that scrolled is still an
// answer, and a chat that died mid-thought must be reported as dead rather
// than waited on forever. Resolve is re-run every tick for the same reason
// Watch re-runs it — a seat that disappears must be SEEN to disappear.
func Await(
	ctx context.Context,
	resolve func(context.Context) (Chat, bool, error),
	options AwaitOptions,
) (Turn, error) {
	options = options.orDefaults()
	start := options.Now()
	turn := Turn{State: StateWorking, Offset: options.Offset}
	offset := options.Offset
	path := ""
	answers := make([]string, 0, 2)
	newestRole := ""
	replied := false
	quietSince := start
	record := awaitRecord{
		openCodeRoots: options.OpenCodeRoots, codex: codexTurnRead{at: -1}, openCodeSeen: map[string]bool{},
	}
	for _, id := range options.OffsetMessages {
		record.openCodeSeen[id] = true
	}
	var starting startWatch
	var chat Chat
	found := false
	resolvedAt := time.Time{}
	resolveFailures := 0
	for {
		if err := ctx.Err(); err != nil {
			return finish(turn, answers, start, options.Now()), err
		}
		// Reading the file is cheap; finding the chat is a whole fleet scan.
		// They run on different clocks so a wait can watch the transcript
		// closely without re-scanning the fleet several times a second — on a
		// loaded box that cost lands on every other chat too.
		// One failed fleet scan is no news of the chat: the last lookup holds
		// and the next poll retries, until UnreadablePolls fail in a row.
		if resolvedAt.IsZero() || options.Now().Sub(resolvedAt) >= options.ResolveEvery {
			resolved, resolvedFound, err := resolve(ctx)
			switch {
			case errors.Is(err, ErrTrustDialog):
				turn.Name, turn.Engine, turn.State = resolved.Name, string(resolved.Engine), StateBlocked
				return finish(turn, answers, start, options.Now()), err
			case err != nil:
				resolveFailures++
				if resolveFailures >= UnreadablePolls {
					return finish(turn, answers, start, options.Now()),
						fmt.Errorf("chat lookup failed %d times in a row: %w", resolveFailures, err)
				}
				obs.Logger(ctx).Warn(
					"await: chat lookup failed; keeping the last one and retrying",
					"failures", resolveFailures,
					obs.FieldErr, err.Error(),
				)
				if resolvedAt.IsZero() {
					if err := waitForNextPoll(ctx, options.Clock, options.Poll); err != nil {
						return finish(turn, answers, start, options.Now()), err
					}
					continue
				}
			default:
				chat, found, resolveFailures = resolved, resolvedFound, 0
				resolvedAt = options.Now()
			}
		}
		if !found {
			if options.Now().Sub(start) >= options.Grace {
				turn.State = StateMissing
				return finish(turn, answers, start, options.Now()), ErrChatGone
			}
			if options.Timeout > 0 && options.Now().Sub(start) >= options.Timeout {
				turn.State = StateMissing
				return finish(turn, answers, start, options.Now()), timedOut(ctx, options, chat, false)
			}
			if err := waitForNextPoll(ctx, options.Clock, options.Poll); err != nil {
				return finish(turn, answers, start, options.Now()), err
			}
			continue
		}
		turn.Name = chat.Name
		turn.Engine = string(chat.Engine)
		if name := record.name(chat); name != path {
			// The chat's record moved — a transcript that did not exist when
			// the message was sent, or a resumed thread writing a new file.
			// The frontier belonged to the old file, so the new one is read
			// whole. A new SPELLING of the same file is not a move: a fresh
			// Claude chat is named by its hook crumb's path until the index
			// has it, then by the index's, and an account whose projects/ is
			// a symlink spells the one file two ways, and a compressed rollout
			// Codex decompressed to resume it holds its lines at the same
			// offsets. Reading it whole again would count the question twice.
			if record.moved(ctx, chat, path, name) {
				offset = 0
			}
			path = name
		}
		entries, next, err := record.read(ctx, chat, path, offset)
		if err != nil {
			return finish(turn, answers, start, options.Now()), err
		}
		offset = next
		turn.Offset = next
		for _, entry := range entries {
			if line := transcript.Condensed(entry); line != "" {
				turn.Trace = append(turn.Trace, line)
				if options.Progress != nil {
					fmt.Fprintln(options.Progress, line)
				}
			}
			switch entry.Role {
			case transcript.RoleUser:
				if turn.Delivered {
					// Someone else is talking to this chat too.
					turn.Superseded = true
				}
				turn.Delivered = true
				// A fresh human turn is a fresh question: whatever was said
				// before it answers something else.
				answers = answers[:0]
				turn.Error = ""
				replied = false
			case transcript.RoleAssistant:
				if chat.Engine == pfmengine.OpenCode && !turn.Delivered {
					break // a turn still running when asked: it answers something else
				}
				answers = append(answers, entry.Text)
				turn.Error = entry.Error
				replied = true
			case transcript.RoleTool:
				if chat.Engine == pfmengine.OpenCode && !turn.Delivered {
					break
				}
				turn.Tools++
				replied = true
			}
			newestRole = entry.Role
		}
		if len(entries) > 0 {
			quietSince = options.Now()
		}
		if options.StopOnDelivery && turn.Delivered {
			turn.State = StateWorking
			return finish(turn, answers, start, options.Now()), nil
		}
		if options.StopOnReply && replied {
			turn.State = StateWorking
			if turn.Error != "" {
				turn.State = StateError
			}
			return finish(turn, answers, start, options.Now()), nil
		}
		answered := len(answers) > 0 &&
			assistantAnswered(newestRole) &&
			options.Now().Sub(quietSince) >= options.Settle
		if answered && !record.turnOpen(ctx, chat, path, offset) {
			turn.State = StateIdle
			return finish(turn, answers, start, options.Now()), nil
		}
		if !chat.Live {
			// The seat is gone. Anything it managed to say before dying is
			// still a real answer and is handed back either way; the caller
			// learns from the error that there will be no more.
			turn.State = StateDead
			return finish(turn, answers, start, options.Now()), ErrChatGone
		}
		var stopped error
		if !turn.Delivered {
			stopped = starting.held(ctx, options, chat, resolvedAt)
		}
		if stopped == nil && options.Timeout > 0 && options.Now().Sub(start) >= options.Timeout {
			stopped = timedOut(ctx, options, chat, turn.Delivered)
		}
		if stopped != nil {
			turn.State = StateWorking
			if errors.Is(stopped, ErrStartHeld) {
				turn.State = StateBlocked
			}
			return finish(turn, answers, start, options.Now()), stopped
		}
		if err := waitForNextPoll(ctx, options.Clock, options.Poll); err != nil {
			return finish(turn, answers, start, options.Now()), err
		}
	}
}

func finish(turn Turn, answers []string, start, now time.Time) Turn {
	turn.Answer = strings.TrimSpace(strings.Join(answers, "\n\n"))
	turn.WaitedSeconds = now.Sub(start).Seconds()
	return turn
}

// sameTranscriptFile says whether two transcript paths name one file,
// following symlinks. A path that cannot be resolved is compared as spelled,
// and the failure is logged: treating it as a move costs a re-read, while
// treating two files as one would lose a turn.
func sameTranscriptFile(ctx context.Context, left, right string) bool {
	return resolvedTranscriptPath(ctx, left) == resolvedTranscriptPath(ctx, right)
}

func resolvedTranscriptPath(ctx context.Context, path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		obs.Logger(ctx).Warn(
			"await: transcript path could not be resolved; comparing it as spelled",
			"path", path,
			obs.FieldErr, err.Error(),
		)
		return filepath.Clean(path)
	}
	return resolved
}
