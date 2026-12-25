package statusline

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/rezzminator/professor/pfm/internal/claudelaunch"
	"github.com/rezzminator/professor/pfm/internal/costledger"
	"github.com/rezzminator/professor/pfm/internal/obs"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// The status line prices a session from the cost ledger (internal/costledger) when one exists:
// Claude Code's own price of every API call, the calls no transcript records included. The main
// line shows the ledger's total as its one dollar amount; Agents prices each sub-agent from the
// ledger rows of that agent and every agent below it. A state the main line must flag carries one of these
// markers, none with an amount in it: the amounts behind them are `pfm tokens`'.
const (
	// markerSinkFailed: the cost sink could not be armed for this launch.
	markerSinkFailed = "sink failed"
	// markerPreempted: the user's own telemetry settings kept the ledger from starting.
	markerPreempted = "ledger preempted"
	// markerLedgerOff: claude.costLedger is false.
	markerLedgerOff = "ledger off"
	// markerUnlogged: no ledger, and the transcripts price below Claude Code's total, so calls
	// no transcript records exist.
	markerUnlogged = "unlogged"
	// markerLedgerUnreadable: the ledger file exists but could not be read.
	markerLedgerUnreadable = "ledger unreadable"
	// markerPreLedger: the session spent money before its ledger began (it started, or ran a launch,
	// without a sink); the one dollar amount holds it, no ledger row does.
	markerPreLedger = "pre-ledger"

	// ledgerToleranceFloor and ledgerToleranceShare: the ledger and Claude Code agree when they
	// differ by at most the larger of one cent and half a percent of Claude Code's total.
	ledgerToleranceFloor = 0.01
	ledgerToleranceShare = 0.005
)

// ledgerBooks is what the main line learned about the session's cost ledger: the ledger itself
// (Present false when none exists), the error that kept a present one from being read, and the
// launch's own record of what the ledger decided (claudelaunch.EnvCostLedger, "" outside a pfm
// launch).
type ledgerBooks struct {
	ledger costledger.Ledger
	err    error
	marker string
}

func (runtime Runtime) pathsEnv() paths.Env {
	if runtime.Env != nil {
		return &paths.MapEnv{Values: runtime.Env}
	}
	return paths.OSEnv{}
}

// readLedgerBooks reads the session's ledger. A payload that names no session has no ledger; any
// other failure to read one is kept in err and logged, never read as "no ledger".
func readLedgerBooks(runtime Runtime, sessionID string) ledgerBooks {
	books := ledgerBooks{marker: runtime.getenv(claudelaunch.EnvCostLedger)}
	if strings.TrimSpace(sessionID) == "" {
		return books
	}
	dir := paths.CostLedgerDir(runtime.pathsEnv(), runtime.Home)
	ledger, err := runtime.Memory.sessionLedger(dir, sessionID)
	if err != nil {
		obs.Logger(context.Background()).Warn(
			"statusline: the cost ledger could not be read; the line falls back to Claude Code's total",
			"dir", dir, "session", sessionID, obs.FieldErr, err.Error(),
		)
		books.err = err
		return books
	}
	if ledger.Faults > 0 {
		obs.Logger(context.Background()).Warn(
			"statusline: the cost ledger holds lines that are not rows; they are left out of its total",
			"dir", dir, "session", sessionID, "lines", ledger.Faults,
		)
	}
	books.ledger = ledger
	return books
}

// ledgerTolerance is how far the ledger and Claude Code may differ before the line says so.
func ledgerTolerance(claudeTotal float64) float64 {
	return math.Max(ledgerToleranceFloor, ledgerToleranceShare*claudeTotal)
}

// preLedgerUSD is what the session spent before its ledger began, in dollars: what the cost-state
// lines of its transcript (Claude Code's own totals at each exit) hold beyond the ledger's rows up
// to that exit (costledger.BeforeLedger).
func preLedgerUSD(rows []costledger.Row, spend agentSpend) float64 {
	return float64(costledger.BeforeLedger(rows, spend.costStates)) / 1e6
}

// completeSpend is the session's one dollar amount when a ledger exists: the ledger's total plus
// what came before it. Claude Code's own total leads only when it is ahead of that by more than
// the tolerance (a call whose row has not reached the ledger yet, a launch that logged nothing);
// within it the ledger's figure stands, so the main line adds up with the agents' spend (Agents) and
// `pfm tokens` to the cent.
func completeSpend(ledgerUSD, beforeUSD, claudeTotal float64) float64 {
	complete := ledgerUSD + beforeUSD
	if claudeTotal-complete > ledgerTolerance(claudeTotal) {
		return claudeTotal
	}
	return complete
}

// spendMarker is the one amount-free flag the main line carries, "" when nothing needs one. What
// the launch recorded comes first: a launch whose ledger failed, was pre-empted or is off is not
// logging, whatever file a previous launch of the session left. Then a ledger that could not be
// read; then spend that precedes the ledger (beforeUSD, a fact of the files: it does not move with
// a call in flight); then, with no ledger, the transcripts' logged price against Claude Code's
// total (loggedUSD, valid when logged). The ledger is never compared with Claude Code's total on
// the line: `pfm tokens` names that difference.
func spendMarker(books ledgerBooks, claudeTotal, loggedUSD float64, logged bool, beforeUSD float64) string {
	switch books.marker {
	case claudelaunch.CostLedgerFailed:
		return markerSinkFailed
	case claudelaunch.CostLedgerPreempted:
		return markerPreempted
	case claudelaunch.CostLedgerOff:
		return markerLedgerOff
	}
	tolerance := ledgerTolerance(claudeTotal)
	switch {
	case books.err != nil:
		return markerLedgerUnreadable
	case beforeUSD > tolerance:
		return markerPreLedger
	case claudeTotal <= 0:
		return ""
	case !books.ledger.Present && logged && claudeTotal-loggedUSD > tolerance:
		return markerUnlogged
	}
	return ""
}

// withLedger preserves native dollars and supplements missing gateway API-equivalent
// spend. Tool calls and advisor spend come only from the transcripts.
func (spend agentSpend) withLedger(ledger agentSpend) agentSpend {
	// Native charges remain authoritative; a subscription-backed gateway row
	// may be absent or explicitly zero. Supplement only its uncovered subtotal.
	ledger.usd += max(0, spend.gateway.usd-ledger.gateway.usd)
	ledger.in += max(int64(0), spend.gateway.in-ledger.gateway.in)
	ledger.out += max(int64(0), spend.gateway.out-ledger.gateway.out)
	ledger.partial = ledger.partial || spend.gateway.partial
	ledger.gateway.present = ledger.gateway.present || spend.gateway.present
	ledger.gateway.usd = max(ledger.gateway.usd, spend.gateway.usd)
	ledger.gateway.in = max(ledger.gateway.in, spend.gateway.in)
	ledger.gateway.out = max(ledger.gateway.out, spend.gateway.out)
	ledger.gateway.partial = ledger.gateway.partial || spend.gateway.partial
	ledger.tools = spend.tools
	ledger.behind = spend.behind // the tool calls, and the cost-states before the ledger, are a floor
	ledger.advisorUSD = spend.advisorUSD
	ledger.advisorUnpriced = spend.advisorUnpriced
	return ledger
}

// gatewaySpend is the transcript's API-equivalent subtotal, not subscription
// dollars charged. It stays separate so native telemetry cannot erase it.
type gatewayCall struct {
	at  time.Time
	usd float64
}

type gatewaySpend struct {
	calls   []gatewayCall
	present bool
	usd     float64
	in, out int64
	partial bool
}

func (g *gatewaySpend) add(other gatewaySpend) {
	g.calls = append(g.calls, other.calls...)
	g.present = g.present || other.present
	g.usd += other.usd
	g.in += other.in
	g.out += other.out
	g.partial = g.partial || other.partial
}

// beforeGatewayOverlap preserves each native exit's remainder. Only calls
// that could precede that exit may overlap it; later API-equivalent calls are
// additive. Historical overlap is unknowable and must leave an explicit floor.
func beforeGatewayOverlap(rows []costledger.Row, spend agentSpend, supplement float64) (float64, bool) {
	before := 0.0
	ambiguous := false
	for _, state := range spend.costStates {
		remainder := float64(costledger.BeforeLedger(rows, []costledger.CostState{state})) / 1e6
		possible := 0.0
		for _, call := range spend.gateway.calls {
			// Until is the next launch's first stamped line, not part of this exit.
			later := !call.at.IsZero() && ((!state.Until.IsZero() && !call.at.Before(state.Until)) ||
				(state.Until.IsZero() && !state.At.IsZero() && call.at.After(state.At)))
			if !later {
				possible += call.usd
			}
		}
		overlap := min(remainder, supplement, possible)
		ambiguous = ambiguous || overlap > 0
		before = max(before, remainder-overlap)
	}
	return before, ambiguous
}

func (g gatewaySpend) note() string {
	if !g.present {
		return ""
	}
	return cMuted + " API-eq" + reset
}
