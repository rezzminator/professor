package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	"github.com/rezzminator/professor/pfm/internal/paths"
	pfmstats "github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	"github.com/rezzminator/professor/pfm/internal/theme"
)

type (
	statsSnapshot = pfmstats.Snapshot
	limitCard     = pfmstats.AccountLimits
	limitWindow   = pfmstats.Window
	chatStat      = pfmstats.Chat
)

type countingStatsSampler struct {
	calls     int
	snapshots []statsSnapshot
}

func (sampler *countingStatsSampler) Sample(_ []compose.Row) (statsSnapshot, error) {
	index := min(sampler.calls, len(sampler.snapshots)-1)
	sampler.calls++
	return sampler.snapshots[index], nil
}

type splitStatsSampler struct {
	fullCalls     int
	resourceCalls int
	limitCalls    int
}

func (sampler *splitStatsSampler) Sample(_ []compose.Row) (statsSnapshot, error) {
	sampler.fullCalls++
	return statsSnapshot{}, errors.New("limits fetch blocked the resource sample")
}

func (sampler *splitStatsSampler) SampleResources(_ []compose.Row) (statsSnapshot, error) {
	sampler.resourceCalls++
	return statsSnapshot{Ready: true}, nil
}

func (sampler *splitStatsSampler) SampleLimits() statsSnapshot {
	sampler.limitCalls++
	card := limitCard{Account: 4, Status: "credential rejected"}
	return statsSnapshot{Ready: true, Limits: []limitCard{card}}
}

type switchingStatsSampler struct {
	fullStarted      chan struct{}
	fullRelease      chan struct{}
	resourceStarted  chan struct{}
	resourceRelease  chan struct{}
	fullSnapshot     statsSnapshot
	resourceSnapshot statsSnapshot
}

func newSwitchingSampler(full, resource statsSnapshot) *switchingStatsSampler {
	return &switchingStatsSampler{
		fullStarted: make(chan struct{}, 1), fullRelease: make(chan struct{}),
		resourceStarted: make(chan struct{}, 1), resourceRelease: make(chan struct{}),
		fullSnapshot: full, resourceSnapshot: resource,
	}
}

func (sampler *switchingStatsSampler) Sample(_ []compose.Row) (statsSnapshot, error) {
	select {
	case sampler.fullStarted <- struct{}{}:
	default:
	}
	<-sampler.fullRelease
	return sampler.fullSnapshot, nil
}

func (sampler *switchingStatsSampler) SampleResources(_ []compose.Row) (statsSnapshot, error) {
	select {
	case sampler.resourceStarted <- struct{}{}:
	default:
	}
	<-sampler.resourceRelease
	return sampler.resourceSnapshot, nil
}

func waitForSample(t *testing.T, started <-chan struct{}) {
	t.Helper()
	testwait.Receive(t, "the sample command to enter its in-flight gate", started)
}

func runStatsCommand(t *testing.T, command tea.Cmd) <-chan tea.Msg {
	t.Helper()
	check(t, command != nil, "tab switch returned no replacement stats command")
	messages := make(chan tea.Msg, 1)
	go func() { messages <- command() }()
	return messages
}

func statsMessage(t *testing.T, messages <-chan tea.Msg) tea.Msg {
	t.Helper()
	message, _ := testwait.Receive(t, "the stats command to complete", messages)
	_, ok := message.(statsSampleMsg)
	check(t, ok, "command returned %T, want statsSampleMsg", message)
	return message
}

var shiftTab = tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift})

func TestRapidLimitsToStatsDropsInFlightLimitsResult(t *testing.T) {
	old := statsSnapshot{Ready: true, Chats: []chatStat{{Seat: "old-resource"}}}
	sampler := newSwitchingSampler(
		statsSnapshot{Ready: true, Limits: []limitCard{{Account: 99}}},
		statsSnapshot{Ready: true, Chats: []chatStat{{Seat: "new-resource"}}},
	)
	snapshot := fixtureSnapshot(120)
	snapshot.StatsSampler = sampler
	model := NewModel(snapshot)
	model.stats = old

	model, _ = applyKey(t, model, shiftTab)
	model, limitsCommand := applyKey(t, model, shiftTab)
	limits := runStatsCommand(t, limitsCommand)
	waitForSample(t, sampler.fullStarted)

	model, statsCommand := applyKey(t, model, shiftTab)
	check(t, model.tab == TabStats, "rapid Limits→Stats landed on tab %d", model.tab)
	close(sampler.fullRelease)
	model = send(model, statsMessage(t, limits))
	stale := model.stats
	check(t, len(stale.Limits) == 0 && len(stale.Chats) == 1 && stale.Chats[0].Seat == "old-resource",
		"stale limits result applied: limits %d, chats %d", len(stale.Limits), len(stale.Chats))

	messages := runStatsCommand(t, statsCommand)
	close(sampler.resourceRelease)
	model = send(model, statsMessage(t, messages))
	same(t, "chats after the replacement", len(model.stats.Chats), 1)
	same(t, "replacement seat", model.stats.Chats[0].Seat, "new-resource")
}

func TestRapidStatsToLimitsDropsInFlightResourceResult(t *testing.T) {
	oldLimits := statsSnapshot{Ready: true, Limits: []limitCard{{Account: 7}}}
	sampler := newSwitchingSampler(
		statsSnapshot{Ready: true, Limits: []limitCard{{Account: 8}}},
		statsSnapshot{Ready: true, Chats: []chatStat{{Seat: "stale-resource"}}},
	)
	snapshot := fixtureSnapshot(120)
	snapshot.StatsSampler = sampler
	model := NewModel(snapshot)
	model.stats = oldLimits

	model, resourceCommand := applyKey(t, model, specialKey(tea.KeyTab))
	resources := runStatsCommand(t, resourceCommand)
	waitForSample(t, sampler.resourceStarted)

	model, limitsCommand := applyKey(t, model, specialKey(tea.KeyTab))
	check(t, model.tab == TabLimits, "rapid Stats→Limits landed on tab %d", model.tab)
	close(sampler.resourceRelease)
	model = send(model, statsMessage(t, resources))
	stale := model.stats
	check(t, len(stale.Limits) == 1 && stale.Limits[0].Account == 7 && len(stale.Chats) == 0,
		"stale resource result applied: limits %d, chats %d", len(stale.Limits), len(stale.Chats))

	messages := runStatsCommand(t, limitsCommand)
	close(sampler.fullRelease)
	model = send(model, statsMessage(t, messages))
	same(t, "limit cards after the replacement", len(model.stats.Limits), 1)
	same(t, "replacement account", model.stats.Limits[0].Account, 8)
}

// tabSample presses Tab the given times and returns the sample the last press asked for.
func tabSample(t *testing.T, sampler *splitStatsSampler, presses int) statsSampleMsg {
	t.Helper()
	snapshot := fixtureSnapshot(120)
	snapshot.StatsSampler = sampler
	model := NewModel(snapshot)
	var command tea.Cmd
	for range presses {
		model, command = applyKey(t, model, specialKey(tea.KeyTab))
	}
	check(t, command != nil, "tab switch returned no stats command")
	message := command()
	sample, ok := message.(statsSampleMsg)
	check(t, ok, "command returned %T, want statsSampleMsg", message)
	check(t, sample.err == nil, "sample err = %v", sample.err)
	return sample
}

func TestStatsTabSamplesResourcesWithoutWaitingForLimits(t *testing.T) {
	sampler := &splitStatsSampler{}
	tabSample(t, sampler, 1)
	same(t, "resource calls", sampler.resourceCalls, 1)
	same(t, "full calls", sampler.fullCalls, 0)
}

func TestLimitsTabSamplesLimitsWithoutReadingResources(t *testing.T) {
	sampler := &splitStatsSampler{}
	sample := tabSample(t, sampler, 2)
	same(t, "limit calls", sampler.limitCalls, 1)
	same(t, "full calls", sampler.fullCalls, 0)
	same(t, "resource calls", sampler.resourceCalls, 0)
	got := sample.snapshot
	check(t, got.Ready && len(got.Limits) == 1, "ready %t, limit cards %d, want true, 1", got.Ready, len(got.Limits))
	same(t, "limit status", got.Limits[0].Status, "credential rejected")
}

func TestStatsSamplerIsLazyAndStopsAfterLeaving(t *testing.T) {
	sampler := &countingStatsSampler{snapshots: []statsSnapshot{{}}}
	snapshot := fixtureSnapshot(120)
	snapshot.StatsSampler = sampler
	model := NewModel(snapshot)
	same(t, "calls after NewModel", sampler.calls, 0)
	model, command := applyKey(t, model, specialKey(tea.KeyTab))
	check(t, command != nil, "entering Stats returned no sample command")
	same(t, "calls before the command runs", sampler.calls, 0)
	message := command()
	same(t, "calls after the command ran", sampler.calls, 1)
	model = send(model, message)
	model, _ = applyKey(t, model, shiftTab)
	updated, command := model.Update(statsTickMsg{generation: model.statsGeneration})
	model = updated.(Model)
	check(t, command == nil, "a tick after leaving Stats returned a command")
	same(t, "calls after the late tick", sampler.calls, 1)
	same(t, "tab", model.tab, TabChats)
}

func card(account int, engine pfmengine.ID, label string, windows ...limitWindow) limitCard {
	return limitCard{Account: account, Engine: engine, Label: label, Windows: windows}
}

func usedWindow(name string, used float64) limitWindow {
	return limitWindow{Name: name, UsedPct: used}
}

func limitsModel(width int, limits ...limitCard) Model {
	model := NewModel(fixtureSnapshot(width))
	model.tab = TabLimits
	model.stats = statsSnapshot{Ready: true, Limits: limits}
	return model
}

func TestLimitsPanelRendersEveryCardState(t *testing.T) {
	now := time.Unix(0, fixtureNowNS)
	home := testjail.Place("/home/test")
	label := func(id int) string {
		return pfmconfig.DisplayAccountDir(home, id, pfmconfig.DefaultAccountDir(home, id))
	}
	projects := filepath.Join(pfmconfig.DefaultAccountDir(home, 1), "projects")
	emoji1 := pfmconfig.Defaults(home, []string{projects}).EmojiFor(1)
	const claude, codex, openCode = pfmengine.Claude, pfmengine.Codex, pfmengine.OpenCode
	absent := func(engine pfmengine.ID, text string) limitCard {
		return limitCard{Engine: engine, Label: text, Status: text, Absent: true}
	}
	skipped := func(account int, why string) limitCard {
		status := "skipped " + label(account) + ": " + why
		return limitCard{Account: account, Engine: claude, Label: label(account), Status: status}
	}

	out := ""
	for _, test := range []struct {
		name          string
		width, height int
		limits        []limitCard
	}{
		{"account windows", 120, 8, []limitCard{{
			Account: 2, Emoji: "🔹",
			Windows: []limitWindow{{Name: "7d-fable", UsedPct: 23, ResetAt: time.Unix(1_800_000_000, 0)}},
		}}},
		{"fancy cards refresh past resets", 120, 10, []limitCard{{
			Account: 1, Emoji: "🥇", Engine: claude,
			Windows: []limitWindow{
				{Name: "5h", UsedPct: 52, ResetAt: now.Add(90 * time.Minute)},
				{Name: "7d", UsedPct: 100, ResetAt: now.Add(-time.Minute)},
			},
		}}},
		{"cached windows under a refresh warning", 120, 9, []limitCard{{
			Account: 2, Emoji: "🥈", Engine: "claude",
			ConfirmedAt: now.Add(-7 * time.Minute),
			Status:      "refresh timed out; showing cached limits",
			Windows:     []limitWindow{{Name: "7d", UsedPct: 73, ResetAt: now.Add(4 * 24 * time.Hour)}},
		}}},
		{"unsupported engine omitted", 120, 10, []limitCard{
			card(1, claude, "", usedWindow("5h", 5)),
			{Account: 1, Engine: openCode, Unsupported: true, Status: "engine ox: no usage source registered"},
		}},
		{"codex shows its first window only", 120, 10, []limitCard{card(1, codex, "Codex 1",
			usedWindow("7d", 2), limitWindow{Name: "7d-reserve"},
			limitWindow{Name: "5h-spark"}, limitWindow{Name: "7d-spark"})}},
		{"no provider max totals", 120, 10, []limitCard{
			card(1, claude, "", usedWindow("5h", 52)),
			card(2, claude, "", usedWindow("5h", 75)),
		}},
		{"engine absences are two dim lines", 120, 8, []limitCard{
			absent(claude, "no Claude accounts configured"),
			absent(codex, "no Codex accounts configured"),
		}},
		{"skips consolidated, unknowns dropped, errors kept", 140, 18, []limitCard{
			{
				Account: 1, Emoji: emoji1, Engine: claude, Label: label(1),
				Windows: []limitWindow{
					{Name: "7d-fable", ResetNote: "reset unavailable"},
					{Name: "unknown[seven_day_nimbus_quill]", ResetNote: "reset unavailable"},
				},
			},
			skipped(3, "credentials rejected"),
			skipped(4, "no valid credentials"),
			{Engine: codex, Label: "Codex", Status: "Codex credential rejected (HTTP 401)"},
		}},
		{"a passed reset shows its note, not a stale bar", 120, 10, []limitCard{{
			Account: 1, Emoji: "🥇", Engine: claude,
			Windows: []limitWindow{
				{Name: "5h", UsedPct: pfmstats.UnknownUsedPct, ResetNote: "reset passed · awaiting refetch"},
				{Name: "7d", UsedPct: 61, ResetAt: now.Add(3 * 24 * time.Hour)},
			},
		}}},
	} {
		model := limitsModel(test.width, test.limits...)
		panel := ansi.Strip(model.renderLimitsPanel(test.width, test.height))
		out += "## " + test.name + "\n" + panel + "\n"
	}
	golden(t, "ui_limits_states.txt", out)
}

func TestLimitsTabScrollsToAccountsBelowTheViewport(t *testing.T) {
	model := limitsModel(80,
		card(1, pfmengine.Claude, "Claude 1", usedWindow("5h", 1)),
		card(2, pfmengine.Claude, "Claude 2", usedWindow("7d", 2)),
		card(1, pfmengine.Codex, "Codex 1", usedWindow("5h-spark", 3)),
	)
	model.height = 12
	before := ansi.Strip(model.renderLimitsPanel(80, 6))
	check(t, !strings.Contains(before, "Codex 1"), "Codex card visible before scrolling:\n%s", before)
	model, command := applyKey(t, model, specialKey(tea.KeyEnd))
	check(t, command == nil && model.limitsOffset != 0,
		"End: command nil %t, offset %d", command == nil, model.limitsOffset)
	has(t, ansi.Strip(model.renderLimitsPanel(80, 6)), "Codex 1", "5h-spark")
}

func TestLimitsTabScrollsAcrossClaudeCodexAndOpenCodeCardsAfterResize(t *testing.T) {
	model := limitsModel(50,
		card(1, pfmengine.Claude, "Claude 1", usedWindow("5h", 1)),
		card(2, pfmengine.Claude, "Claude 2", usedWindow("7d", 2)),
		card(1, pfmengine.Codex, "Codex 1", usedWindow("5h", 3)),
		card(2, pfmengine.Codex, "Codex 2", usedWindow("7d", 4)),
		card(1, pfmengine.OpenCode, "OpenCode 1", usedWindow("5h", 5)),
		card(2, pfmengine.OpenCode, "OpenCode 2", usedWindow("7d", 6)),
	)
	model.height = 12
	before := ansi.Strip(model.renderLimitsPanel(50, 6))
	check(t, !strings.Contains(before, "OpenCode 2"), "last card visible before scrolling:\n%s", before)
	model, command := applyKey(t, model, specialKey(tea.KeyEnd))
	check(t, command == nil && model.limitsOffset != 0,
		"End: command nil %t, offset %d", command == nil, model.limitsOffset)
	has(t, ansi.Strip(model.renderLimitsPanel(50, 6)), "OpenCode", " 6%", "7d")

	model.height = 30
	model, command = applyKey(t, model, specialKey(tea.KeyHome))
	check(t, command == nil && model.limitsOffset == 0,
		"Home: command nil %t, offset %d", command == nil, model.limitsOffset)
	has(t, ansi.Strip(model.renderLimitsPanel(80, 30)),
		"Claude", "Codex", "OpenCode", " 1% used", " 4% used", " 6% used")
}

func TestLimitsTabRendersRuleAboveHeader(t *testing.T) {
	model := limitsModel(120, limitCard{
		Account: 1, Emoji: "🥇", Engine: pfmengine.Claude,
		Windows: []limitWindow{usedWindow("5h", 5)},
	})
	panel := ansi.Strip(model.renderLimitsPanel(120, 10))
	ruleAt, headerAt := -1, -1
	for index, line := range strings.Split(panel, "\n") {
		if ruleAt < 0 && strings.Contains(line, "──") {
			ruleAt = index
		}
		if headerAt < 0 && strings.Contains(line, "account 1") {
			headerAt = index
		}
	}
	check(t, ruleAt >= 0 && headerAt >= 0 && ruleAt <= headerAt,
		"rule at %d, header at %d:\n%s", ruleAt, headerAt, panel)
}

func TestLimitBarsRoundToWholeFontGlyphsAndFullTail(t *testing.T) {
	_ = NewModel(fixtureSnapshot(120))
	left := ansi.Strip(limitBar(52.4, 20))
	right := ansi.Strip(limitBar(55, 20))
	full := ansi.Strip(limitBar(100, 20))
	same(t, "52.4% bar", left, "[▰▰▰▰▰▰▰▰▰▰▱▱▱▱▱▱▱▱▱▱]")
	same(t, "55% bar", right, "[▰▰▰▰▰▰▰▰▰▰▰▱▱▱▱▱▱▱▱▱]")
	// Block elements (U+2580–U+259F) are custom glyphs in VS Code's WebGL terminal
	// and rendered as stale/blank cells; the bar must never use one.
	for _, bar := range []string{left, right, full} {
		block := strings.IndexFunc(bar, func(r rune) bool { return r >= 0x2580 && r <= 0x259F })
		check(t, block < 0, "bar uses a block element: %q", bar)
	}
	has(t, full, "FULL]")
}

func TestLimitPercentageUsesStableHighContrastForeground(t *testing.T) {
	palette := theme.Load("default")
	configureStyles(palette)
	t.Cleanup(func() { configureStyles(theme.Load("default")) })
	now := time.Unix(0, 0)
	line := renderLimitWindow(now, usedWindow("5h", 4), 80)
	style := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(palette.Header))
	has(t, line, style.Render("  4% used"))
	narrow := renderLimitWindow(now, usedWindow("5h", 4), 38)
	has(t, ansi.Strip(narrow), "4% used")
	same(t, "narrow width", lipgloss.Width(ansi.Strip(narrow)), 38)
}

func TestLimitsTabNarrowRowsDropResetAndNeverWrap(t *testing.T) {
	model := limitsModel(50)
	now := time.Unix(0, model.nowNS)
	model.stats.Limits = []limitCard{{
		Account: 1, Emoji: "🥇", Engine: pfmengine.Claude,
		Windows: []limitWindow{{Name: "7d-fable", UsedPct: 52.4, ResetAt: now.Add(14 * time.Minute)}},
	}}
	panel := ansi.Strip(model.renderLimitsPanel(50, 8))
	check(t, !strings.Contains(panel, "↻"), "narrow panel keeps the reset:\n%s", panel)
	for _, line := range strings.Split(panel, "\n") {
		check(t, lipgloss.Width(line) == 50, "line width %d, want 50: %q", lipgloss.Width(line), line)
	}
}

// A 429 sampled end to end — the stats door records the shared backoff, the sampler
// words the status, renderLimitCards draws the card — says "limits unavailable" at
// most once and keeps the retry time on the card at a wide pane and a narrow one. The
// status used to wrap the backoff message in a second "limits unavailable:", which
// pushed the retry time past a narrow pane's edge.
func TestRateLimitedLimitCardSaysUnavailableOnceAndKeepsTheRetryTime(t *testing.T) {
	home := t.TempDir()
	t.Setenv(paths.EnvHome, home)
	configDir := filepath.Join(home, ".claude")
	err := os.MkdirAll(configDir, 0o700)
	check(t, err == nil, "mkdir config dir: %v", err)
	credentials := `{"claudeAiOauth":{"accessToken":"fixture-oauth-token-not-a-real-secret"}}`
	err = os.WriteFile(filepath.Join(configDir, ".credentials.json"), []byte(credentials), 0o600)
	check(t, err == nil, "write credentials: %v", err)
	// cmd/pfm wires each engine's usage source; the real Claude one is wired here
	// so the card comes out of the same path a running picker takes.
	if _, err := pfmstats.UsageSourceFor(pfmengine.Claude); err != nil {
		pfmstats.RegisterUsageSource(pfmengine.Claude, claudeengine.UsageSource{})
	}
	now := time.Unix(1_800_000_000, 0)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	sampler := pfmstats.NewLimitsSampler([]pfmstats.LimitAccount{
		{ID: 6, Engine: pfmengine.Claude, Label: "account 6", ConfigDir: configDir},
	})
	sampler.Endpoint = server.URL
	sampler.Now = func() time.Time { return now }
	limits, _ := sampler.Sample(context.Background())
	same(t, "limit cards", len(limits), 1)

	utcClock(t)
	model := limitsModel(120, limits...)
	wide := strings.Join(model.renderLimitCards(118), "\n")
	narrow := strings.Join(model.renderLimitCards(50), "\n")
	golden(t, "ui_limits_rate_limited.txt", ansi.Strip(wide+"\n"+narrow))
}

func TestUsageSparkScalesToTheBusiestSample(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		deltas []int64
		want   string
	}{
		{"no history yet", nil, "…"},
		{"all idle", []int64{0, 0, 0}, "___"},
		{"burst after idle", []int64{0, 100}, "_¯"},
		{"mixed", []int64{50, 100, 25}, "⎻¯⎽"},
	} {
		t.Run(test.name, func(t *testing.T) {
			same(t, test.name, usageSpark(test.deltas), test.want)
		})
	}
}

func TestStatsCursorFollowsSeatAcrossCPUSort(t *testing.T) {
	model := NewModel(fixtureSnapshot(120))
	model.tab = TabStats
	model.statsSort = StatsSortCPU
	apply := func(cpuA, cpuB float64) {
		model.applyStats(statsSnapshot{Ready: true, Chats: []chatStat{
			{Seat: "socket-a", Name: "A", CPUPercent: cpuA, CPUValid: true},
			{Seat: "socket-b", Name: "B", CPUPercent: cpuB, CPUValid: true},
		}})
	}
	apply(10, 20)
	same(t, "selected seat", model.selectedStatsKey(), "socket-b")
	apply(30, 5)
	same(t, "selected seat after the sort flips", model.selectedStatsKey(), "socket-b")
	same(t, "cursor", model.statsCursor, 1)
}

func TestStatsHeaderRendersSwapSeparate(t *testing.T) {
	model := NewModel(fixtureSnapshot(120))
	model.tab = TabStats
	model.stats = statsSnapshot{Ready: true, Header: pfmstats.Header{
		CPUPercent: 12, CPUValid: true, PSIPercent: 34, RAMPercent: 56, SwapPercent: 78,
	}}
	want := " CPU 12% · PSI 34% · RAM 56% · SWAP 78%" + strings.Repeat(" ", 81)
	same(t, "stats header", ansi.Strip(model.renderStatsHeader(120)), want)
}

func TestStatsPanelsRenderEveryColumnInItsColour(t *testing.T) {
	model := NewModel(fixtureSnapshot(140))
	model.tab = TabStats
	model.stats = statsSnapshot{
		Ready: true,
		Chats: []chatStat{{
			Name: "BUILD:one", Engine: "claude", CPUPercent: 12.5, CPUValid: true,
			RSSBytes: 2 << 20, RAMPercent: 3.5, TokenCount: 1_250_000, TokensKnown: true,
			TokensPerMinute: 625_000, TokenRateValid: true, GearCount: 2,
		}},
		Docker: []pfmstats.Container{{
			Name: "professor-web", Image: "registry.example/professor:web",
			CPUPercent: 4.5, CPUValid: true,
			MemoryBytes: 128 << 20, LimitBytes: 512 << 20, MemoryPercent: 25,
		}},
	}
	panels := quoteANSI(model.renderStatsPanel(140, 8))
	model.statsSubtab = StatsDocker
	panels += quoteANSI(model.renderStatsPanel(140, 8))

	model.statsSubtab = StatsChats
	openCode := pfmengine.MustLookup(pfmengine.OpenCode).LongName
	model.stats = statsSnapshot{Ready: true, Chats: []chatStat{
		{Name: "UNKNOWN", Engine: "claude", CPUValid: true, TokenCount: 100, TokensKnown: true},
		{
			Name: "ACTIVE", Engine: "codex", CPUValid: true, TokenCount: 200, TokensKnown: true,
			TokensPerMinute: 125, TokenRateValid: true,
		},
		{Name: "IDLE", Engine: "claude", CPUValid: true, TokenCount: 300, TokensKnown: true, TokenRateValid: true},
		{Name: "OPEN", Engine: openCode, CPUValid: true},
	}}
	golden(t, "ui_stats_columns.ansi", panels+quoteANSI(model.renderStatsPanel(140, 10)))
}
