package stats

import (
	"fmt"

	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// applyOMPUsage counts one omp call: an assistant message's or a side call's
// (model_usage) whole usage, its cache reads again as claudeTokens counts them.
func (entry *tokenCacheEntry) applyOMPUsage(line []byte) error {
	record, _ := transcript.DecodeOMPRecord(line)
	usage := record.Usage
	if message := record.DecodeMessage(); message != nil {
		usage = message.Usage
	}
	if usage == nil {
		return nil
	}
	if min(usage.Input, usage.Output, usage.CacheRead, usage.CacheWrite) < 0 {
		return fmt.Errorf("omp usage contains a negative token count")
	}
	total := usage.Context() + usage.Output
	entry.ompTokens += total
	entry.known = entry.known || total > 0
	return nil
}
