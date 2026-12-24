package headless

import (
	"context"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// WithTurnStart is status with TurnStartedAt as its final State has it: every
// door that changes the State of an inspected status ends in it.
func (status Status) WithTurnStart() Status {
	status.TurnStartedAt = ""
	if status.State == StateWorking {
		status.TurnStartedAt = status.turnStart
	}
	return status
}

// turnStartSuffix ends a SEEN or WORKING row, after every older member, with
// when the working seat's turn began.
func turnStartSuffix(status Status) string {
	if status.TurnStartedAt == "" {
		return ""
	}
	return " turn_started_at=" + status.TurnStartedAt
}

// codexTurnRead holds a Codex rollout's turn record as last read, keyed by the
// transcript offset it was read at, so a quiet file is scanned once, not once
// per poll.
type codexTurnRead struct {
	at    int64
	state transcript.CodexTurnState
}

// open says whether the rollout's newest turn record leaves a turn running —
// the end-record rule Inspect applies (applyCodexTurnRecord). Codex writes
// assistant commentary between the tool calls of one turn, so a quiet gap
// after it is not an answer until a task_complete or a turn_aborted lands. A
// rollout holding no turn record keeps the newest-entry rule, and so does one
// whose turn records cannot be read (logged, read false): the answer is
// already in hand, though no turn record proved it whole.
func (read *codexTurnRead) open(ctx context.Context, path string, offset int64) (open, readOK bool) {
	if read.at != offset {
		meta, err := transcript.ReadMeta(path, string(pfmengine.Codex))
		if err != nil {
			obs.Logger(ctx).Warn(
				"await: Codex turn records could not be read; the newest entry decides",
				"path", path,
				obs.FieldErr, err.Error(),
			)
			return false, false
		}
		read.at, read.state = offset, meta.CodexTurn
	}
	return read.state == transcript.CodexTurnOpen, true
}
