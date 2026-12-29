package statusline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/filestamp"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// ledgerViewVersion names the kept view's format; any other reads as none kept.
const ledgerViewVersion = 1

// ledgerTally is what a set of ledger rows billed, in the integers the rows carry.
type ledgerTally struct {
	Total costledger.Totals `json:"total"`
	// Gateway is each gateway row's price in micros, in order, null where none arrived.
	Gateway    []*int64 `json:"gateway,omitempty"`
	GatewayIn  int64    `json:"gateway_in,omitempty"`
	GatewayOut int64    `json:"gateway_out,omitempty"`
}

// tallyOf totals rows.
func tallyOf(rows []costledger.Row) ledgerTally {
	tally := ledgerTally{Total: costledger.Sum(rows)}
	gateway := map[string]bool{}
	for index := range rows {
		row := &rows[index]
		if _, known := gateway[row.Model]; !known {
			gateway[row.Model] = gatewayModel(row.Model)
		}
		if gateway[row.Model] {
			tally.Gateway = append(tally.Gateway, row.CostUSDMicros)
			tally.GatewayIn += row.InputTokens + row.CacheReadTokens + row.CacheCreationTokens
			tally.GatewayOut += row.OutputTokens
		}
	}
	return tally
}

// join adds the rows of other, which follow tally's own.
func (tally *ledgerTally) join(other *ledgerTally) {
	sum, more := &tally.Total, &other.Total
	sum.Rows += more.Rows
	sum.UnknownCost += more.UnknownCost
	sum.Micros += more.Micros
	sum.InputTokens += more.InputTokens
	sum.OutputTokens += more.OutputTokens
	sum.CacheReadTokens += more.CacheReadTokens
	sum.CacheCreationTokens += more.CacheCreationTokens
	tally.Gateway = append(tally.Gateway, other.Gateway...)
	tally.GatewayIn += other.GatewayIn
	tally.GatewayOut += other.GatewayOut
}

// spend is what the rows billed: Claude Code's own price, every prompt token (uncached, cache
// read, cache write) and every output token. A row whose cost never arrived leaves the sum a
// floor; priced counts the rows that carry a cost.
func (tally *ledgerTally) spend() agentSpend {
	sum := tally.Total
	spend := agentSpend{
		usd:        float64(sum.Micros) / 1e6,
		in:         sum.InputTokens + sum.CacheReadTokens + sum.CacheCreationTokens,
		out:        sum.OutputTokens,
		priced:     sum.Rows - sum.UnknownCost,
		partial:    sum.UnknownCost > 0,
		fromLedger: true,
		gateway:    gatewaySpend{present: len(tally.Gateway) > 0, in: tally.GatewayIn, out: tally.GatewayOut},
	}
	for _, micros := range tally.Gateway {
		if micros == nil {
			spend.gateway.partial = true
			continue
		}
		spend.gateway.usd += float64(*micros) / 1e6
	}
	return spend
}

// ledgerSpend is what rows billed.
func ledgerSpend(rows []costledger.Row) agentSpend {
	tally := tallyOf(rows)
	return tally.spend()
}

// ledgerView is one session's ledger indexed for Agents: what each agent's rows billed and
// the agent tree its parent_agent_id values draw.
type ledgerView struct {
	ByAgent  map[string]ledgerTally `json:"by_agent"`
	Children map[string][]string    `json:"children"`
}

func newLedgerView(rows []costledger.Row) *ledgerView {
	view := &ledgerView{ByAgent: map[string]ledgerTally{}, Children: map[string][]string{}}
	byAgent := map[string][]costledger.Row{}
	edges := map[[2]string]bool{}
	for index := range rows {
		row := &rows[index]
		byAgent[row.AgentID] = append(byAgent[row.AgentID], *row)
		parent := row.ParentAgentID
		if row.AgentID == "" || row.AgentID == costledger.UnknownAgent || parent == "" || parent == row.AgentID ||
			edges[[2]string{parent, row.AgentID}] {
			continue
		}
		edges[[2]string{parent, row.AgentID}] = true
		view.Children[parent] = append(view.Children[parent], row.AgentID)
	}
	for id, own := range byAgent {
		view.ByAgent[id] = tallyOf(own)
	}
	return view
}

// spend is what agent id and every agent below it billed, at any depth, the tree being the ledger's
// edges joined with the meta files' (metaChildren: parent to children). False when the ledger
// holds no row of any of them yet: its calls reach the ledger up to 20 s late.
func (view *ledgerView) spend(id string, metaChildren map[string][]string) (agentSpend, bool) {
	var tally ledgerTally
	seen := map[string]bool{}
	queue := []string{id}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		if own, billed := view.ByAgent[next]; billed {
			tally.join(&own)
		}
		queue = append(queue, view.Children[next]...)
		queue = append(queue, metaChildren[next]...)
	}
	if tally.Total.Rows == 0 {
		return agentSpend{}, false
	}
	return tally.spend(), true
}

// keptLedgerView is a session's view as the last call computed it, and the ledger it stands for:
// the stamps of the ledger's files, taken before they were read.
type keptLedgerView struct {
	Version int         `json:"version"`
	Of      string      `json:"of"`
	View    *ledgerView `json:"view"`
}

// loadLedgerView reads the session's ledger for Agents, under the runtime's home and env (the main
// line's readLedgerBooks reads the same one): nil when the payload names no session or the session
// has no ledger. A ledger that cannot be read is told on warn and leaves the rows on their
// transcripts' pricing. Agents is called about once a second while agents run, and a long session's
// ledger is megabytes that change once in ten of those calls, so the view is kept beside the scan
// checkpoints and answers while the ledger's files keep their stamps.
func loadLedgerView(runtime Runtime, sessionID string) *ledgerView {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	dir := paths.CostLedgerDir(runtime.pathsEnv(), runtime.Home)
	of, keptPath := ledgerOf(dir, sessionID), ""
	if of != "" && runtime.scans.dir != "" {
		digest := sha256.Sum256([]byte(of[:strings.IndexByte(of, '\n')]))
		keptPath = filepath.Join(runtime.scans.dir, "agent-ledger-"+hex.EncodeToString(digest[:16])+".json")
		if view := readKeptLedgerView(runtime, keptPath, of); view != nil {
			return view
		}
	}
	ledger, err := costledger.ForSession(dir, sessionID)
	if err != nil {
		fmt.Fprintf(runtime.Warn, "%s: cost ledger (rows price from transcripts): %v\n", agentsWho, err)
		return nil
	}
	if !ledger.Present {
		return nil
	}
	view := newLedgerView(ledger.Rows)
	if keptPath != "" {
		body, err := json.Marshal(keptLedgerView{Version: ledgerViewVersion, Of: of, View: view})
		if err == nil {
			err = atomicfile.WriteDisposable(keptPath, body, 0o600)
		}
		if err != nil {
			fmt.Fprintf(
				runtime.Warn,
				"%s: keep the ledger view (the next call reads the ledger again): %v\n",
				agentsWho,
				err,
			)
		}
	}
	return view
}

// ledgerOf names the session's ledger as it stands: its path, then its files' stamps. "" when they
// cannot be told, which costs a whole read that tells why.
func ledgerOf(dir, sessionID string) string {
	path, err := costledger.Path(dir, sessionID)
	if err != nil {
		return ""
	}
	of := path
	for _, file := range []string{path, filepath.Join(costledger.ObservationsDir(dir), filepath.Base(path))} {
		stamp, err := filestamp.Of(file)
		if err != nil {
			return ""
		}
		of += "\n" + stamp.String()
	}
	return of
}

// readKeptLedgerView is the view kept at path when it stands for the ledger of; nil otherwise.
func readKeptLedgerView(runtime Runtime, path, of string) *ledgerView {
	body, err := os.ReadFile(path)
	// Empty is none: a power cut leaves a disposably written file so.
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(body) == 0 {
		return nil
	}
	var kept keptLedgerView
	if err == nil {
		err = json.Unmarshal(body, &kept)
	}
	if err != nil {
		fmt.Fprintf(runtime.Warn, "%s: kept ledger view %s (reading the ledger): %v\n", agentsWho, path, err)
		return nil
	}
	if kept.Version != ledgerViewVersion || kept.Of != of {
		return nil
	}
	return kept.View
}
