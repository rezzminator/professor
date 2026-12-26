package transcript

import (
	"context"
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/codexmeta"
)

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
