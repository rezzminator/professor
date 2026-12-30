package tokens

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

// omp sessions. COUNTING RULE: every assistant message and every model_usage
// entry (a side call: a title, a recap, a compaction) carries its own usage,
// so a session is the plain sum of both, on every branch of its file, each
// priced at its own model from the table. A fork's file repeats the entries it
// was made from under their own ids and stamps: such an entry is counted once,
// in the session that began first. omp's own recorded cost is summed beside
// the estimate as OMP USD and never stands in for it.

var engineOMP = pfmengine.MustLookup(pfmengine.OMP).LongName

// ompRow is one session of the --omp table.
type ompRow struct {
	id, model, label string
	at               float64
	in, read, write  int64
	out, reasoning   int64
	cost, recorded   float64
	calls, unpriced  int
	// The side calls (model_usage) among calls, unpriced and cost.
	side, sideUnpriced int
	sideCost           float64
}

// runOMP prints one bounded row per omp session in the window, a sub-agent's its own.
func (a *auditor) runOMP(ctx context.Context) (int, error) {
	if len(a.ompRoots) == 0 {
		return 1, failure("no omp root is configured; pass --omp-root DIR")
	}
	var missing []string
	for _, root := range a.ompRoots {
		dir := pfmengine.OMPSessionsRoot(root)
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			missing = append(missing, dir+" is missing")
		}
	}
	if len(missing) == len(a.ompRoots) {
		return 1, failure("no omp sessions could be read: %s", strings.Join(missing, "; "))
	}
	for _, note := range missing {
		a.scan.notes = append(a.scan.notes, "omp sessions "+note)
	}
	files := a.ompFiles()
	seen := map[string]bool{}
	var rows []ompRow
	offProject, copied := 0, 0
	for index := range files {
		if err := ctx.Err(); err != nil {
			return 1, err
		}
		if a.opts.project != "" && !strings.Contains(files[index].head.CWD, a.opts.project) {
			offProject++
			continue
		}
		row, copies := a.ompSession(&files[index], seen)
		copied += copies
		if row.calls != 0 {
			rows = append(rows, row)
		}
	}
	a.scan.files = len(rows)
	if a.scan.skippedOld != 0 {
		a.scan.notes = append(a.scan.notes, num(float64(a.scan.skippedOld))+" sessions older than the window")
	}
	if offProject != 0 {
		a.scan.notes = append(a.scan.notes, num(float64(offProject))+" sessions outside --project "+a.opts.project)
	}
	if copied != 0 {
		a.scan.notes = append(a.scan.notes, num(float64(copied))+
			" calls a fork repeats from the session it was made from — counted once, there")
	}
	slices.SortStableFunc(rows, func(left, right ompRow) int {
		return cmp.Or(cmp.Compare(right.cost, left.cost),
			cmp.Compare(right.in+right.read+right.write+right.out, left.in+left.read+left.write+left.out))
	})
	a.printOMP(rows, len(files))
	if len(a.scan.readErrors) != 0 {
		return 1, nil
	}
	return 0, nil
}

// ompSession sums the calls of one session file inside the window; seen holds
// the entries counted before it, copied how many of its own were among them.
func (a *auditor) ompSession(file *ompFile, seen map[string]bool) (row ompRow, copied int) {
	row = ompRow{id: file.head.ID, label: kindMain}
	if at, ok := transcript.ParseTimestamp(file.head.Timestamp, time.UTC); ok {
		row.at = mtimeMs(at)
	}
	agent, previous := "", math.NaN()
	err := eachLine(file.path, func(line []byte) {
		record, ok := transcript.DecodeOMPRecord(line)
		if !ok {
			a.scan.badLines++
			return
		}
		if record.Type == transcript.OMPSessionInit {
			agent = cmp.Or(record.Agent, agent)
		}
		usage, provider, model, side := record.Usage, record.Provider, record.Model, true
		switch record.Type {
		case transcript.OMPModelUsage:
		case transcript.OMPMessageEntry:
			message := record.DecodeMessage()
			if message == nil {
				a.scan.badLines++
				return
			}
			if message.Role != transcript.RoleAssistant {
				return
			}
			usage, provider, model, side = message.Usage, message.Provider, message.Model, false
		default:
			return
		}
		if usage == nil {
			// omp writes a usage on both: an entry without one is malformed
			a.scan.badLines++
			return
		}
		if stamp, ok := transcript.ParseTimestamp(record.Timestamp, time.UTC); ok {
			previous = mtimeMs(stamp)
		} else {
			previous = a.undatedAt(file.path, previous)
		}
		if previous < a.since {
			return
		}
		if record.ID != "" {
			key := record.ID + " " + record.Timestamp
			if seen[key] {
				copied++
				return
			}
			seen[key] = true
		}
		if usage.Cost != nil && usage.Cost.Total != nil {
			row.recorded += *usage.Cost.Total
		}
		if usage.Context()+usage.Output == 0 {
			a.scan.syntheticCalls++
			return
		}
		row.calls++
		row.in += usage.Input
		row.read += usage.CacheRead
		row.write += usage.CacheWrite
		row.out += usage.Output
		row.reasoning += usage.ReasoningTokens
		usd := a.ompCost(provider, model, usage)
		if usd == nil {
			row.unpriced++
		} else {
			row.cost += *usd
		}
		if !side {
			row.model = model
			return
		}
		row.side++
		if usd == nil {
			row.sideUnpriced++
		} else {
			row.sideCost += *usd
		}
	})
	if err != nil {
		a.scan.readErrors = append(a.scan.readErrors, file.path+": "+describe(err))
	}
	if file.sub {
		row.label = "subagent (" + cmp.Or(agent, strings.TrimSuffix(filepath.Base(file.path), ".jsonl")) + ")"
	}
	return row, copied
}

// ompCost prices one omp call at its own model, nil (rendered "n/a") when no
// row or rate prices it. The part of a cache write omp names no 1-hour lifetime
// for bills at the 5-minute rate.
func (a *auditor) ompCost(provider, model string, usage *transcript.OMPUsage) *float64 {
	if row, found := openCodePriceRow(a.prices.table, provider, model); found {
		billed := pricing.ClaudeUsage{
			Input: usage.Input, Output: usage.Output, CacheRead: usage.CacheRead, Write5m: usage.CacheWrite,
		}
		if usage.CacheTTL != nil {
			billed.Write1h = min(usage.CacheTTL.Ephemeral1h, usage.CacheWrite)
			billed.Write5m -= billed.Write1h
		} else if usage.CacheWrite != 0 && row.Engine == pricing.EngineClaude {
			a.scan.tierUnknownCalls++
		}
		if parts, ok := row.ResponseCostParts(billed); ok {
			usd := parts.Total()
			return &usd
		}
	}
	a.unpriced(provider, model)
	return nil
}
