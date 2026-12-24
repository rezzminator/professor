package transcript

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// metaBackward folds a plain transcript's lines newest first, up to the newest
// value of each fact a chat's status states.
type metaBackward struct {
	meta     *Meta
	codex    bool
	turnDone bool // the turn times are settled
	resumed  bool // the row after this one is a Stop hook's
	closedBy string
	// turnFound settles CodexTurn; prompted is a user_message met before it.
	turnFound, prompted bool
}

// readMetaBackward sets meta's Model, turn times and, for a Codex rollout,
// CodexTurn and context, reading the plain transcript at path from its end
// back to the oldest line one of them needs: the newest turn's first row, or
// its last where that turn ended (TurnStartUnixNS then stays 0). A fact the
// transcript never states costs the whole file.
//
// shortcut: it takes the last turn row in file order where the fold takes the
// newest stamp; take the newest of a few rows if an engine writes them out of order.
func readMetaBackward(ctx context.Context, path, engine string, meta *Meta) error {
	fold := metaBackward{meta: meta, codex: engine == string(pfmengine.Codex)}
	err := eachLineBackward(ctx, path, func(line []byte) bool {
		var parsed metaRecord
		// A line past metaMaxLine is one ReadMeta skips unread.
		if len(line) > metaMaxLine || DecodeTolerant(scannedLine(line), &parsed) != nil {
			return true
		}
		if !fold.turnDone {
			fold.turn(&parsed, engine)
		}
		if fold.codex {
			fold.codexRow(&parsed)
			return !fold.turnDone || !fold.turnFound || meta.Model == "" || !meta.ContextKnown ||
				meta.ContextWindow == 0
		}
		if meta.Model == "" && parsed.Type == RoleAssistant && !parsed.IsSidechain &&
			parsed.Message.Model != syntheticModel {
			meta.Model = parsed.Message.Model
		}
		return !fold.turnDone || meta.Model == ""
	})
	if err != nil {
		return fmt.Errorf("read the end of transcript %s: %w", path, err)
	}
	return nil
}

// turn is foldTurn read backward.
func (fold *metaBackward) turn(parsed *metaRecord, engine string) {
	mark, at := markTurn(parsed, engine)
	switch mark {
	case turnNone:
		return
	case turnResume:
		fold.resumed = true
		return
	case turnClose:
		id := parsed.Message.ID
		if !fold.resumed && (id == "" || id != fold.closedBy) {
			// The newest turn ended here, or the row after this one opened it.
			fold.turnDone = true
			if fold.meta.LastTurnUnixNS == 0 {
				fold.meta.LastTurnUnixNS, fold.meta.TurnClosed, fold.meta.TurnClosedBy = at, true, id
			}
			return
		}
		fold.resumed, fold.closedBy = false, id
	}
	if fold.meta.LastTurnUnixNS == 0 {
		fold.meta.LastTurnUnixNS = at
	}
	fold.meta.TurnStartUnixNS = at
	fold.turnDone = mark == turnPrompt
}

// codexRow is applyMeta's Codex half read backward: the newest turn record
// decides CodexTurn, and a user_message after an ended turn opens the next.
func (fold *metaBackward) codexRow(parsed *metaRecord) {
	meta := fold.meta
	if meta.Model == "" {
		meta.Model = parsed.Payload.Model
	}
	if !fold.turnFound {
		switch parsed.Payload.Type {
		case codexTaskStartedType:
			meta.CodexTurn, fold.turnFound = CodexTurnOpen, true
		case codexTaskCompleteType, codexTurnAbortedType:
			meta.CodexTurn, fold.turnFound = CodexTurnEnded, true
			if fold.prompted {
				meta.CodexTurn = CodexTurnOpen
			}
		case codexUserMessageType:
			fold.prompted = true
		}
	}
	if info := parsed.Payload.Info; parsed.Payload.Type == "token_count" && info != nil {
		if last := info.LastTokenUsage; !meta.ContextKnown && last != nil && last.TotalTokens != nil &&
			*last.TotalTokens > 0 {
			meta.ContextTokens, meta.ContextKnown = *last.TotalTokens, true
		}
		if meta.ContextWindow == 0 && info.ModelContextWindow > 0 {
			meta.ContextWindow = info.ModelContextWindow
		}
	}
}

// CodexTier is the model and effort the newest turn of the Codex rollout at
// path was set to run on; either is "" when no turn states it.
func CodexTier(ctx context.Context, path string) (model, effort string, err error) {
	read := func(line []byte) (found bool) {
		record, ok := DecodeCodexRecord(line)
		if kind, _ := record.Kind(); !ok || kind != "turn_context" {
			return false
		}
		payload, ok := record.DecodePayload()
		if !ok || payload == nil {
			return false
		}
		model, _ = stringMember(payload.Model)
		effort, _ = stringMember(payload.Effort)
		return true
	}
	if codexmeta.Compressed(path) { // readable only from its start
		_, _, err = ReadLines(path, 0, func(line []byte, _ bool) { read(line) })
	} else {
		err = eachLineBackward(ctx, path, func(line []byte) bool { return !read(line) })
	}
	if err != nil {
		return "", "", fmt.Errorf("read the newest turn of rollout %s: %w", path, err)
	}
	return model, effort, nil
}
