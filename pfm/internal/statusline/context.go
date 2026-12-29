package statusline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rezzminator/professor/pfm/internal/atomicfile"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/pricing"
	"github.com/rezzminator/professor/pfm/internal/transcript"
)

const rootProjectKey = "root"

type contextGauge struct {
	model         string
	transcriptErr bool
	tokens        int64
	known         bool
	capacityState string
	cacheHit      int
	percent       int
	percentKnown  bool
	window        int64
	humanPrompts  int
	marker        string
	transcript    bool
	// scanned is what the gauge's pass over the transcript billed, nil when
	// that pass failed, a floor (behind) when the render's budget stopped it:
	// the spend segment reuses it instead of reading the same file again.
	scanned *agentSpend
}

// sessionSpendSegment is the main line's spend, "Σ $4.68 · 6.5M in · 31.0K out · 46 tools sink failed"
// in its fullest form (spendText): exactly ONE dollar amount in every state, then prompt tokens,
// output tokens and tool calls. With a cost ledger the
// amount is the complete session total (completeSpend): the ledger's total — Claude Code's own
// price of every API call of the session, the ones no transcript records included — plus the spend
// the ledger never saw (preLedgerUSD), unless Claude Code's payload is ahead of that by more than the
// tolerance; the tokens are the ledger's sums. That total is the main thread's rows plus every
// top-level sub-agent row of the ledger plus the before-ledger spend, and `pfm tokens`' session total. Without one the amount is Claude Code's cost.total_cost_usd and the tokens are the
// transcripts', this chat's and every sub-agent's, priced at the served table; with no Claude Code
// figure the logged price leads. Tool calls are always the transcripts'. A floor carries "+?" (a
// call whose cost never arrived, a model the table cannot price); a transcript that cannot be
// read is "?" in its place. A state worth flagging ends in one marker with no amount in it
// (spendMarker); the amounts behind a marker are `pfm tokens`'.
func sessionSpendSegment(
	data input,
	prices *pricing.Prices,
	books ledgerBooks,
	scanned *agentSpend,
	scans transcriptScans,
) spendText {
	total := data.Cost.TotalCostUSD
	var spend agentSpend
	readable := strings.TrimSpace(data.TranscriptPath) != ""
	if readable {
		var err error
		if spend, err = sessionSpend(data.TranscriptPath, prices, scanned, scans); err != nil {
			readable = false
		}
	}
	return scans.memory.spendSegment(prices, total, readable, books.marker, func() spendText {
		return spendSegment(total, spend, readable, books)
	})
}

// spendSegment is sessionSpendSegment once the session's spend is read:
// readable is false when it could not be.
func spendSegment(total float64, spend agentSpend, readable bool, books ledgerBooks) spendText {
	text := spendText{countsKnown: true, tools: spend.tools, toolsKnown: readable}
	if books.ledger.Present {
		native := ledgerSpend(books.ledger.Rows)
		booked := spend.withLedger(native)
		before := preLedgerUSD(books.ledger.Rows, spend)
		if supplement := booked.usd - native.usd; supplement > 0 {
			var ambiguous bool
			before, ambiguous = beforeGatewayOverlap(books.ledger.Rows, spend, supplement)
			booked.partial = booked.partial || ambiguous
		}
		text.usd, text.usdKnown = completeSpend(booked.usd, before, total), true
		text.in, text.out, text.floor = booked.in, booked.out, booked.partial || booked.behind
		text.marker, text.gateway = spendMarker(books, text.usd, 0, false, before), booked.gateway
		return text
	}
	if !readable {
		return spendText{usd: total, usdKnown: total > 0, marker: spendMarker(books, total, 0, false, 0)}
	}
	logged := spend.priced > 0 || !spend.partial
	text.usd, text.usdKnown = spend.usd, logged
	if total > 0 {
		if spend.gateway.present {
			total = max(total, spend.usd)
		}
		text.usd, text.usdKnown = total, true
	}
	text.in, text.out, text.floor = spend.in, spend.out, spend.partial && (logged || spend.behind)
	text.marker, text.gateway = spendMarker(books, total, spend.usd, logged, 0), spend.gateway
	return text
}

// transcriptGauge makes the transcript authoritative whenever it can be read.
// The harness percentage is retained only for absent or unreadable transcripts,
// and for one whose fold the render's budget left short of its end.
func transcriptGauge(runtime Runtime, data input, project string, scan *spendScan) contextGauge {
	usage := data.ContextWindow.CurrentUsage
	fallback := contextGauge{
		model:    data.Model.ID,
		percent:  gaugePercent(data.ContextWindow.UsedPercentage),
		tokens:   usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens,
		cacheHit: -1,
	}
	// A zero from the harness is no measurement either (a payload between a
	// compaction and the next request reports an empty window): it draws ?%.
	fallback.known = fallback.tokens > 0
	fallback.percentKnown = !openAIModel(data.Model.ID) && data.ContextWindow.UsedPercentage > 0
	fallback.window, fallback.capacityState = resolvedContextWindow(runtime, data, transcript.Meta{})
	if fallback.known && fallback.window > 0 {
		fallback.percent = gaugePercent(float64(fallback.tokens) * 100 / float64(fallback.window))
	}
	if data.TranscriptPath == "" {
		return fallback
	}
	kind := "gauge-" + string(runtime.Engine)
	fold, isHeld := runtime.Memory.heldState(kind, data.TranscriptPath).(*gaugeFold)
	if !isHeld {
		fold = newGaugeFold(string(runtime.Engine), scan)
		runtime.Memory.holdFold(kind, data.TranscriptPath, fold)
	} else if fold.Spend != nil && scan != nil {
		fold.Spend.reprice(scan.prices)
	}
	scan = fold.Spend
	done, err := runtime.scans.fold(data.TranscriptPath, kind, fold)
	if err != nil {
		fallback.transcriptErr = true
		return fallback
	}
	if !done {
		// The budget ran out before the fold reached the end: the transcript's
		// facts are an older prefix's, so the gauge keeps the harness's and the
		// spend is a floor, +?, until a later render catches up.
		if scan != nil {
			scanned := scan.total()
			scanned.partial, scanned.behind = true, true
			fallback.scanned = &scanned
		}
		return fallback
	}
	meta := fold.Meta.Meta
	fallback.cacheHit = fold.CacheHit
	fallback.model = currentModel(data.Model.ID, meta.Model)
	if data.Model.ID == "" {
		fallback.window, fallback.capacityState = resolvedContextWindow(runtime, data, meta)
		if fallback.known && fallback.window > 0 {
			fallback.percent = gaugePercent(float64(fallback.tokens) * 100 / float64(fallback.window))
		}
	}
	if scan != nil {
		scanned := scan.total()
		fallback.scanned = &scanned
	}
	// A readable transcript without a usable current request is not a zero gauge.
	if !meta.ContextKnown {
		return fallback
	}
	// A compaction's estimate is the floor plus the boundary's own count, no
	// model's counters: a model switched right after it keeps the estimate.
	if !meta.CompactedAfterUsage && data.Model.ID != "" && meta.Model != "" &&
		canonicalContextModel(data.Model.ID) != canonicalContextModel(meta.Model) {
		return fallback
	}
	window, state := resolvedContextWindow(runtime, data, meta)
	meta.ContextWindow = window
	gauge := fallback
	gauge.window, gauge.capacityState = window, state
	gauge.percentKnown = window > 0
	gauge.tokens, gauge.known = meta.ContextTokens, true
	gauge.percent = gaugePercent(meta.ContextPercent())
	gauge.humanPrompts, gauge.transcript = meta.HumanPrompts, true
	floorPath := contextFloorPath(runtime, project)
	if meta.CompactedAfterUsage {
		estimate := readContextFloor(floorPath) + meta.PostCompactTokens
		if estimate > 0 {
			gauge.tokens = estimate
			meta.ContextTokens = estimate
		}
		gauge.percent = gaugePercent(meta.ContextPercent())
		gauge.marker = "~"
		return gauge
	}
	if meta.ContextTokens > 0 {
		floor := readContextFloor(floorPath)
		if floor == 0 || meta.ContextTokens < floor {
			writeContextFloor(floorPath, meta.ContextTokens)
		}
	}
	return gauge
}

// gaugeFold is everything transcriptGauge takes from the main transcript in
// its one pass: ReadMeta's fold, the newest completed call's cache hit, and on
// Claude the spend scan. Its exported fields are the whole fold, which a scan
// checkpoint keeps; a Codex rollout folds the same way without the spend.
type gaugeFold struct {
	Meta     transcript.MetaFold `json:"meta"`
	CacheHit int                 `json:"cacheHit"`
	Spend    *spendScan          `json:"spend,omitempty"`
	engine   string
	// ownSpend is the scan Spend must be: a checkpoint decodes into it, and one
	// that dropped or added it is refused (loaded), never folded on without it.
	ownSpend *spendScan
}

// newGaugeFold folds engine's transcript, into spend too when it is not nil.
func newGaugeFold(engine string, spend *spendScan) *gaugeFold {
	return &gaugeFold{engine: engine, CacheHit: -1, Spend: spend, ownSpend: spend}
}

func (fold *gaugeFold) reset() {
	if fold.ownSpend != nil {
		fold.ownSpend.reset()
	}
	*fold = gaugeFold{CacheHit: -1, Spend: fold.ownSpend, engine: fold.engine, ownSpend: fold.ownSpend}
}

func (fold *gaugeFold) loaded() error {
	if fold.Spend != fold.ownSpend {
		return errors.New("gauge fold whose spend scan is missing or not this engine's")
	}
	if fold.Spend != nil {
		return fold.Spend.loaded()
	}
	return nil
}

func (fold *gaugeFold) line(line []byte) {
	fold.Meta.Line(line, fold.engine)
	if fold.Spend != nil {
		fold.Spend.line(line)
	}
	// Reuse the completed-call cache rule without another transcript read.
	var record struct {
		Type      string `json:"type"`
		Sidechain bool   `json:"isSidechain"`
		Message   struct {
			Usage *transcriptUsage `json:"usage"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &record) == nil && record.Type == entryAssistant && !record.Sidechain &&
		record.Message.Usage != nil &&
		record.Message.Usage.reportsCache {
		u := record.Message.Usage
		if hit := cacheHitPercent(u.CacheRead, u.CacheCreation, u.Input); hit >= 0 {
			fold.CacheHit = hit
		}
	}
}

func resolvedContextWindow(runtime Runtime, data input, meta transcript.Meta) (int64, string) {
	if override, err := strconv.ParseInt(runtime.getenv("PFM_CONTEXT_WINDOW"), 10, 64); err == nil && override > 0 {
		return override, ""
	}
	if runtime.Engine == pfmengine.Codex && meta.ContextWindow > 0 {
		return meta.ContextWindow, ""
	}
	model := currentModel(data.Model.ID, meta.Model)
	if model == "" {
		model = data.Model.DisplayName
	}
	if openAIModel(model) {
		return runtime.catalog().capacity(model)
	}
	if data.ContextWindow.ContextWindowSize > 0 {
		return data.ContextWindow.ContextWindowSize, ""
	}
	return 0, "unknown"
}

func contextWindow(runtime Runtime, data input, meta transcript.Meta) int64 {
	window, _ := resolvedContextWindow(runtime, data, meta)
	return window
}

func contextFloorPath(runtime Runtime, project string) string {
	cacheRoot := runtime.getenv("XDG_CACHE_HOME")
	if cacheRoot == "" {
		cacheRoot = filepath.Join(runtime.Home, ".cache")
	}
	engineID := runtime.Engine
	if engineID == "" {
		engineID = pfmengine.Claude
	}
	harness := pfmengine.MustLookup(engineID).LongName
	return filepath.Join(cacheRoot, "pfm-statusline", harness+"-"+sanitizeProject(project)+".txt")
}

func sanitizeProject(project string) string {
	if strings.TrimSpace(project) == "" {
		return rootProjectKey
	}
	project = filepath.ToSlash(filepath.Clean(project))
	var sanitized strings.Builder
	separator := false
	for _, character := range project {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' {
			sanitized.WriteRune(character)
			separator = false
			continue
		}
		if sanitized.Len() > 0 && !separator {
			sanitized.WriteByte('-')
			separator = true
		}
	}
	name := strings.Trim(sanitized.String(), "-")
	if name == "" {
		return rootProjectKey
	}
	if len(name) > 80 {
		name = strings.TrimRight(name[:80], "-")
		if name == "" {
			return rootProjectKey
		}
	}
	return name
}

func readContextFloor(path string) int64 {
	body, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "statusline: read context floor %s: %v\n", path, err)
		}
		return 0
	}
	floor, err := strconv.ParseInt(strings.TrimSpace(string(body)), 10, 64)
	if err != nil {
		fmt.Fprintf(os.Stderr, "statusline: parse context floor %s: %v\n", path, err)
		return 0
	}
	if floor <= 0 {
		fmt.Fprintf(os.Stderr, "statusline: context floor %s is non-positive: %d\n", path, floor)
		return 0
	}
	return floor
}

func writeContextFloor(path string, floor int64) {
	if floor <= 0 {
		return
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "statusline: create context floor directory %s: %v\n", directory, err)
		return
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "statusline: secure context floor directory %s: %v\n", directory, err)
		return
	}
	if err := atomicfile.Write(path, []byte(strconv.FormatInt(floor, 10)+"\n"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "statusline: write context floor %s: %v\n", path, err)
	}
}

// gaugePercent is a context or rate-limit share as the statusline shows it:
// rounded to the nearest whole percent, so 69.1K of 1.0M reads 7%, never a
// truncated 6%; a window not yet full stops at 99, so 100% always means full.
func gaugePercent(share float64) int {
	rounded := int(math.Round(share))
	if rounded >= 100 && share < 100 {
		return 99
	}
	return rounded
}
