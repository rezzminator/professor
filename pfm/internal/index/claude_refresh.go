package index

import (
	"context"
	"fmt"
	"os"

	"github.com/rezzminator/professor/pfm/internal/store"
)

// RefreshClaudeTranscript rereads the one known transcript previous, so a chat
// about to be opened is read as its file now stands without walking every
// other one. A file it cannot read is an error and keeps its row.
func RefreshClaudeTranscript(ctx context.Context, database *store.Store, previous store.Transcript) error {
	info, err := os.Stat(previous.Path)
	if err != nil {
		return fmt.Errorf("stat Claude transcript: %w", err)
	}
	full, _, err := claudeParser.state(ctx, database)
	if err != nil {
		return fmt.Errorf("read Claude parser generation: %w", err)
	}
	file := diskFile{ID: previous.UUID, Path: previous.Path, Size: info.Size(), MTimeNS: info.ModTime().UnixNano()}
	start, base := int64(0), store.Transcript{}
	if shouldDelta(file, true, previous.Size, previous.ParsedOffset, full) {
		start, base = previous.ParsedOffset, previous
	}
	transcript, _, err := parseClaudeTranscriptFile(ctx, file, start, base)
	if err != nil {
		return fmt.Errorf("refresh Claude transcript %q: %w", previous.Path, err)
	}
	return writeTranscriptUpdates(ctx, database, []store.Transcript{transcript})
}
