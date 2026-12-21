package transcript

import (
	"context"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// ReadNewest reads a transcript whole: ReadMeta, then Tail's newest entry.
func ReadNewest(ctx context.Context, path, engine string, maxBytes int) (Reading, error) {
	return newestReading(ctx, path, engine, maxBytes, true)
}

// newestReading is ReadNewest; without fold its Meta is the file's stat
// (SizeBytes, ModifiedUnixNS) and a Codex rollout's CodexTurn, read from its
// end (codexTurnBackward), the transcript never folded whole.
func newestReading(ctx context.Context, path, engine string, maxBytes int, fold bool) (Reading, error) {
	var meta Meta
	if fold {
		var err error
		if meta, err = ReadMeta(path, engine); err != nil {
			return Reading{}, err
		}
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return Reading{}, fmt.Errorf("stat transcript %s: %w", path, err)
		}
		meta.SizeBytes, meta.ModifiedUnixNS = info.Size(), info.ModTime().UnixNano()
		if engine == string(pfmengine.Codex) {
			if meta.CodexTurn, err = codexTurnBackward(ctx, path); err != nil {
				return Reading{}, err
			}
		}
	}
	betweenStatAndRead(path)
	entries, _, err := Tail(ctx, path, engine, 1, maxBytes)
	if err != nil {
		return Reading{}, err
	}
	// Tail may read records appended after ReadMeta's stat: the reading is
	// dated by a stat taken after both reads, never before its newest record.
	after, err := os.Stat(path)
	if err != nil {
		return Reading{}, fmt.Errorf("restat transcript: %w", err)
	}
	if modNS := after.ModTime().UnixNano(); modNS > meta.ModifiedUnixNS {
		meta.ModifiedUnixNS = modNS
	}
	reading := Reading{Meta: meta}
	if len(entries) > 0 {
		reading.Last, reading.HasLast = entries[len(entries)-1], true
	}
	return reading, nil
}

// StateReader is the Reader a state verdict needs and nothing more: each Read
// is the newest entry, the file's stat and a Codex rollout's turn record
// (Meta.CodexTurn), each read from the file's end; no transcript is folded
// whole, so Meta holds nothing else. It keeps no cursors.
func StateReader() *Reader { return &Reader{stateOnly: true} }

// codexTurnBackward is ReadMeta's CodexTurn read from the rollout's end
// (eachLineBackward), back only to its newest turn record: that record
// decides, and a user_message after an ended turn opens the next one, as the
// fold's applyMeta has it. A compressed rollout, readable only from its start,
// is folded whole.
func codexTurnBackward(ctx context.Context, path string) (CodexTurnState, error) {
	if codexmeta.Compressed(path) {
		meta, err := ReadMeta(path, string(pfmengine.Codex))
		return meta.CodexTurn, err
	}
	turn, prompted := CodexTurnUnrecorded, false
	err := eachLineBackward(ctx, path, func(line []byte) bool {
		var parsed metaRecord
		// A line past metaMaxLine is one ReadMeta skips unread.
		if len(line) > metaMaxLine || DecodeTolerant(scannedLine(line), &parsed) != nil {
			return true
		}
		switch parsed.Payload.Type {
		case codexTaskStartedType:
			turn = CodexTurnOpen
		case codexTaskCompleteType, codexTurnAbortedType:
			turn = CodexTurnEnded
			if prompted {
				turn = CodexTurnOpen
			}
		case codexUserMessageType:
			prompted = true
			return true
		default:
			return true
		}
		return false
	})
	if err != nil {
		return CodexTurnUnrecorded, fmt.Errorf("read Codex turn records %s: %w", path, err)
	}
	return turn, nil
}
