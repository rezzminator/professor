package statusline

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const (
	// checkpointEvery spaces the checkpoints of a fold Memory holds: the memory
	// resumes the next render, the file only the next worker.
	checkpointEvery = 30 * time.Second
	// listingSettles is how old a directory's mtime must be before its listing
	// is held: a file added in the same clock tick as the listing leaves the
	// mtime as it was.
	listingSettles = 2 * time.Second
)

// Memory is what a process that renders one chat again and again hands from
// one render to the next: each piece stands only while the file it was read
// from keeps its stamp (filestamp), so a render shows what a first render of
// the same files would. Nil remembers nothing. Not for concurrent renders.
type Memory struct {
	prices   *pricing.Prices
	pricedBy [2]filestamp.Stamp

	ledger costledger.Follower
	folds  map[string]*heldFold

	agentsDir   string
	agentsStamp filestamp.Stamp
	agentIDs    []string
	spends      map[string]heldSpend

	// changes counts everything read anew: while it stands still, so does what
	// was computed from it.
	changes uint64
	segment heldSegment
}

// heldFold is one whole-transcript fold kept as it stood after a read.
type heldFold struct {
	state foldState
	stamp filestamp.Stamp // zero: not at the file's end
	from  transcript.Resume
	torn  bool // state holds a line cut mid-write: no read resumes from it
	saved time.Time
}

type heldSpend struct {
	stamp  filestamp.Stamp
	prices *pricing.Prices
	spend  agentSpend
}

// heldSegment is the spend segment computed at changes for one payload total.
type heldSegment struct {
	changes  uint64
	prices   *pricing.Prices
	total    float64
	readable bool // the session's spend could be read
	marker   string
	text     spendText
}

// stampOrNone is path's stamp; one that cannot be taken is told on warn and reads
// as no file, which matches nothing held.
func stampOrNone(path string, warn io.Writer) filestamp.Stamp {
	stamp, err := filestamp.Of(path)
	if err != nil {
		fmt.Fprintf(warn, "statusline: %v (reading it again)\n", err)
	}
	return stamp
}

// servedPrices is LoadServedPrices, read again only when the price table or
// the override changed.
func (memory *Memory) servedPrices(home, configPath string, stderr io.Writer, who string) *pricing.Prices {
	if memory == nil {
		return LoadServedPrices(home, configPath, stderr, who)
	}
	by := [2]filestamp.Stamp{
		stampOrNone(paths.PricesStatePath(home), stderr), stampOrNone(pfmconfig.PricesPath(configPath), stderr),
	}
	if memory.prices == nil || by != memory.pricedBy {
		memory.prices, memory.pricedBy = LoadServedPrices(home, configPath, stderr, who), by
		memory.changes++
	}
	return memory.prices
}

// sessionLedger is costledger.ForSession over the ledger as far as it was read.
func (memory *Memory) sessionLedger(dir, sessionID string) (costledger.Ledger, error) {
	if memory == nil {
		return costledger.ForSession(dir, sessionID)
	}
	ledger, changed, err := memory.ledger.ForSession(dir, sessionID)
	if changed {
		memory.changes++
	}
	return ledger, err
}

// heldState is the fold kind keeps of path, for the caller to fold on; nil
// when there is none.
func (memory *Memory) heldState(kind, path string) foldState {
	if memory == nil || memory.folds[kind+"\x00"+path] == nil {
		return nil
	}
	return memory.folds[kind+"\x00"+path].state
}

// holdFold keeps state for the next render: the one fold worth its memory, the
// chat's own transcript.
func (memory *Memory) holdFold(kind, path string, state foldState) {
	if memory == nil || memory.heldState(kind, path) == state {
		return
	}
	memory.folds = map[string]*heldFold{kind + "\x00" + path: {state: state}}
}

// held is the record of state, nil when Memory does not hold it.
func (memory *Memory) held(kind, path string, state foldState) *heldFold {
	if memory == nil || memory.heldState(kind, path) != state {
		return nil
	}
	return memory.folds[kind+"\x00"+path]
}

// changed counts one thing read anew.
func (memory *Memory) changed() {
	if memory != nil {
		memory.changes++
	}
}

// agents lists the sub-agents whose meta file is in dir, from the last listing
// while the directory is unchanged.
func (memory *Memory) agents(dir string, warn io.Writer) ([]string, error) {
	if memory == nil {
		return listAgents(dir)
	}
	stamp := stampOrNone(dir, warn)
	if !stamp.Absent() && dir == memory.agentsDir && stamp == memory.agentsStamp {
		return memory.agentIDs, nil
	}
	memory.changes++
	if dir != memory.agentsDir {
		memory.spends = map[string]heldSpend{}
	}
	memory.agentsDir, memory.agentsStamp = dir, filestamp.Stamp{}
	ids, err := listAgents(dir)
	if err == nil && stamp.SettledBefore(clock.Real.Now().Add(-listingSettles)) {
		memory.agentsStamp, memory.agentIDs = stamp, ids
	}
	return ids, err
}

// listAgents is the ids of the agents whose meta file is in dir.
func listAgents(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	var ids []string
	for _, entry := range entries {
		if id, isMeta := transcript.SubagentMetaID(entry.Name()); isMeta && !entry.IsDir() {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// agentSpend is readTranscriptSpend of sub-agent id's transcript, priced again
// only when the transcript or the prices changed. A read that failed or
// stopped at the budget is never held.
func (memory *Memory) agentSpend(dir, id string, prices *pricing.Prices, scans transcriptScans) (agentSpend, error) {
	path := transcript.SubagentTranscript(dir, id)
	if memory == nil {
		return readTranscriptSpend(path, prices, scans)
	}
	stamp := stampOrNone(path, scans.warn)
	if held, ok := memory.spends[id]; ok && !stamp.Absent() && held.stamp == stamp && held.prices == prices {
		return held.spend, nil
	}
	memory.changes++
	spend, err := readTranscriptSpend(path, prices, scans)
	if err != nil || spend.behind {
		delete(memory.spends, id)
		return spend, err
	}
	spend.costStates = nil // add leaves them out
	memory.spends[id] = heldSpend{stamp: stamp, prices: prices, spend: spend}
	return spend, nil
}

// spendSegment is compute's answer, the held one while nothing it is computed
// from changed.
func (memory *Memory) spendSegment(
	prices *pricing.Prices, total float64, readable bool, marker string, compute func() spendText,
) spendText {
	if memory == nil {
		return compute()
	}
	held := &memory.segment
	if held.changes != memory.changes || memory.changes == 0 || held.prices != prices || held.total != total ||
		held.readable != readable || held.marker != marker {
		*held = heldSegment{
			changes: memory.changes, prices: prices, total: total, readable: readable, marker: marker, text: compute(),
		}
	}
	return held.text
}
