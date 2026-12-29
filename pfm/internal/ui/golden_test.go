package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	pfmstats "github.com/rezzminator/professor/pfm/internal/stats"
	"github.com/rezzminator/professor/pfm/internal/theme"
)

func TestRenderGoldens(t *testing.T) {
	// A fixed zone: the ledger footer formats time.Unix, which is local time (right in
	// production), so without this the goldens pass only on the machine that wrote them.
	utcClock(t)
	// Models are built inside each subtest: NewModel sets package styles and account medals.
	at := func(build func(int) Model, width int) func() Model { return func() Model { return build(width) } }
	screens := []struct {
		file  string
		model func() Model
	}{
		{"ui_workbench_80.ansi", at(workbenchGoldenModel, 80)},
		{"ui_80.ansi", at(fixtureModel, 80)},
		{"ui_120.ansi", at(fixtureModel, 120)},
		{"ui_codex_only_80.ansi", func() Model { return engineOnlyGoldenModel(pfmengine.Codex, 80) }},
		{"ui_claude_only_80.ansi", func() Model { return engineOnlyGoldenModel(pfmengine.Claude, 80) }},
		{"ui_opencode_80.ansi", at(openCodeGoldenModel, 80)},
		{"stats_chats_80.ansi", at(statsGoldenModel, 80)},
		{"stats_chats_120.ansi", at(statsGoldenModel, 120)},
		{"ui_limits_80.ansi", at(limitsGoldenModel, 80)},
		{"ui_limits_120.ansi", at(limitsGoldenModel, 120)},
		{"ui_cosmos_80.ansi", at(cosmosGoldenModel, 80)},
		{"ui_cosmos_120.ansi", at(cosmosGoldenModel, 120)},
		{"ui_cosmos_sky_80.ansi", at(cosmosSkyGoldenModel, 80)},
		{"ui_cosmos_classic_80.ansi", at(cosmosClassicGoldenModel, 80)},
		// `[` puts the playhead five minutes back: after the spawn, before the inject.
		{"ui_cosmos_replay_80.ansi", at(cosmosReplayGoldenModel, 80)},
		// `s`: the first star takes the canvas, its spawn edge leaving the frame.
		{"ui_cosmos_focus_80.ansi", func() Model { return send(cosmosGoldenModel(80), printableKey('s')) }},
		// Down selects the first node: the reticle, and its card on the query row.
		{"ui_cosmos_select_80.ansi", func() Model { return send(cosmosGoldenModel(80), specialKey(tea.KeyDown)) }},
		{"ui_cosmos_seeded_80.ansi", at(cosmosSeededGoldenModel, 80)},
		{"ui_schedule_fired_80.ansi", func() Model { return NewModel(scheduleFiredGoldenSnapshot(80, true)) }},
		// A refresh no longer carrying the flag clears it.
		{"ui_schedule_cleared_80.ansi", func() Model {
			model := NewModel(scheduleFiredGoldenSnapshot(80, true))
			return send(model, RefreshMsg{Snapshot: scheduleFiredGoldenSnapshot(80, false)})
		}},
		{"ui_schedule_error_80.ansi", func() Model {
			snapshot := fixtureSnapshot(80)
			snapshot.ScheduleError = "list unseen schedule chats: database is locked"
			return NewModel(snapshot)
		}},
	}
	for _, screen := range screens {
		t.Run(screen.file, func(t *testing.T) { golden(t, screen.file, quoteANSI(screen.model().View().Content)) })
	}
	t.Run("ui_plain.txt", func(t *testing.T) { golden(t, "ui_plain.txt", RenderPlain(fixtureSnapshot(120))) })
	t.Run("ui.tsv", func(t *testing.T) { golden(t, "ui.tsv", RenderTSV(fixtureSnapshot(120))) })
}

// golden compares got with testdata/golden/{file}; PFM_UPDATE_GOLDENS=1 rewrites the file.
func golden(t *testing.T, file, got string) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "golden", file)
	if os.Getenv("PFM_UPDATE_GOLDENS") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("regenerate %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(want, []byte(got)) {
		t.Fatalf("%s: %v %s\nwant:\n%s\nactual:\n%s\nGOLDEN testdata/golden/%s = %q",
			path, err, firstDifference(want, []byte(got)), want, got, file, got)
	}
}

// utcClock renders in a fixed zone, so a golden pins the code and not the machine's clock.
func utcClock(t *testing.T) {
	restore := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = restore })
}

// scheduleFiredGoldenSnapshot is the fixture with its fourth row, a mid-list
// resumable chat, flagged (or not) as holding an unseen fired schedule.
func scheduleFiredGoldenSnapshot(width int, fired bool) Snapshot {
	snapshot := fixtureSnapshot(width)
	const scheduleFiredID = "44444444-4444-4444-8444-444444444444"
	for index := range snapshot.Rows {
		if snapshot.Rows[index].ID == scheduleFiredID {
			snapshot.Rows[index].ScheduleFired = fired
		}
	}
	return snapshot
}

func fixtureModel(width int) Model {
	return NewModel(fixtureSnapshot(width))
}

func openCodeGoldenModel(width int) Model {
	snapshot := fixtureSnapshot(width)
	snapshot.Rows = []compose.Row{{
		Kind: compose.ResumeOpenCode, ID: "oc-golden", Name: "OpenCode session",
		Project: "alpha", CWD: "/work/alpha", PromptCount: 3,
		ActivityNS: fixtureNowNS - int64(time.Minute),
	}}
	snapshot.MergeNewChat = false
	return NewModel(snapshot)
}

func engineOnlyGoldenModel(engine pfmengine.ID, width int) Model {
	snapshot := fixtureSnapshot(width)
	snapshot.Rows = slices.DeleteFunc(snapshot.Rows, func(row compose.Row) bool {
		return compose.EngineForKind(row.Kind) != engine
	})
	snapshot.MergeNewChat = false
	if engine == pfmengine.Codex {
		snapshot.PrimaryAccount, snapshot.AccountIDs, snapshot.AccountEmojis = 0, nil, nil
	} else {
		snapshot.CodexPrimaryAccount, snapshot.CodexAccountIDs, snapshot.CodexAccountEmojis = 0, nil, nil
	}
	return NewModel(snapshot)
}

func statsGoldenModel(width int) Model {
	model := NewModel(fixtureSnapshot(width))
	model.tab = TabStats
	model.stats = pfmstats.Snapshot{
		Ready: true,
		Header: pfmstats.Header{
			CPUPercent: 12, CPUValid: true, PSIPercent: 3,
			RAMPercent: 44, SwapPercent: 16,
		},
		Chats: []pfmstats.Chat{
			{
				Seat: "active", Name: "BUILD:active", Engine: "claude",
				CPUPercent: 10, CPUValid: true, RSSBytes: 2 << 20, RAMPercent: 3.5,
				TokenCount: 1_250_000, TokensKnown: true,
				TokensPerMinute: 625_000, TokenRateValid: true, GearCount: 2,
				Spark: []int64{0, 120_000, 640_000, 900_000, 450_000, 20_000, 80_000},
			},
			{
				Seat: "idle", Name: "REVIEW:idle", Engine: "codex",
				CPUPercent: 0, CPUValid: true, RSSBytes: 1 << 20, RAMPercent: 1.5,
				TokenCount: 750_000, TokensKnown: true,
				TokensPerMinute: 0, TokenRateValid: true,
				Spark: []int64{0, 0, 0, 0},
			},
			{
				Seat: "new", Name: "NEW:first-sample", Engine: "claude",
				RSSBytes: 512 << 10, RAMPercent: 0.5,
				TokenCount: 5_000, TokensKnown: true,
			},
		},
	}
	return model
}

func limitsGoldenModel(width int) Model {
	model := NewModel(fixtureSnapshot(width))
	model.tab = TabLimits
	model.height = 24
	now := time.Unix(0, fixtureNowNS)
	model.stats = pfmstats.Snapshot{Ready: true, Limits: []pfmstats.AccountLimits{
		{
			Account:     1,
			Emoji:       "🥇",
			Engine:      pfmengine.Claude,
			Label:       "account 1",
			Plan:        "Max 20x",
			ConfirmedAt: now.Add(-12 * time.Second),
			Windows: []pfmstats.Window{
				{Name: "5h", UsedPct: 52.4, ResetAt: now.Add(2*time.Hour + 14*time.Minute)},
				{Name: "7d-fable", UsedPct: 95, ResetAt: now.Add(14 * time.Minute)},
			},
		},
		{
			Account:     2,
			Emoji:       "🥈",
			Engine:      pfmengine.Claude,
			Label:       "account 2",
			Plan:        "Pro",
			ConfirmedAt: now.Add(-40 * time.Second),
			Windows: []pfmstats.Window{
				{Name: "5h", UsedPct: 55, ResetAt: now.Add(4 * time.Hour)},
				{Name: "7d", UsedPct: 100, ResetAt: now.Add(-time.Minute)},
			},
		},
		{
			Engine:      pfmengine.Codex,
			Label:       "Codex",
			Plan:        "pro",
			ConfirmedAt: now.Add(-2 * time.Minute),
			Windows: []pfmstats.Window{
				{Name: "7d", UsedPct: 31, ResetAt: now.Add(6*24*time.Hour + 20*time.Hour)},
			},
		},
		{
			Account: 4,
			Emoji:   "🍀",
			Engine:  pfmengine.Claude,
			Label:   "account 4",
			Status:  "Claude credential rejected (HTTP 403)",
		},
		{Account: 3, Engine: pfmengine.Claude, Label: "account 3", Status: "skipped account 3: no valid credentials"},
	}}
	return model
}

// cosmosGoldenSnapshot is the fixture on a fixed UTC clock, replay shape (live=false). The sky
// widget gets this absolute time, so a local zone would draw another starfield per machine.
func cosmosGoldenSnapshot(width int, noSky bool) Snapshot {
	return cosmosSnapshot(width, noSky, false)
}

func cosmosSnapshot(width int, noSky, live bool) Snapshot {
	snapshot := fixtureSnapshot(width)
	snapshot.NoSky = noSky
	nowNS := time.Date(2027, time.January, 15, 8, 0, 0, 0, time.UTC).UnixNano()
	shift := nowNS - snapshot.NowNS
	snapshot.NowNS = nowNS
	for index := range snapshot.Rows {
		if snapshot.Rows[index].ActivityNS != 0 {
			snapshot.Rows[index].ActivityNS += shift
		}
	}
	snapshot.Cosmos = compose.BuildCosmos(snapshot.Rows, cosmosGoldenEvents(nowNS, snapshot.Rows), nowNS, live)
	return snapshot
}

// cosmosGoldenEvents is the ledger every cosmos golden is cut from: one inject 300ms old, so
// its 1500ms comet is mid-flight with the sky on, and one spawn ten minutes old.
func cosmosGoldenEvents(nowNS int64, rows []compose.Row) []fleetdb.CommsEvent {
	return []fleetdb.CommsEvent{
		{
			ID:   2,
			AtNS: nowNS - int64(300*time.Millisecond), Kind: fleetdb.KindCall,
			SenderUUID: rows[0].ID, Target: rows[1].Name,
			Message: "QA: cosmos goldens are pinned",
		},
		{
			ID:   1,
			AtNS: nowNS - int64(10*time.Minute), Kind: fleetdb.KindSpawn,
			SenderUUID: rows[0].ID, Target: rows[4].Name,
			Message: "begin the child seat",
		},
	}
}

// cosmosReplayGoldenModel seeds the timeline as a sample does: the scrub keys refuse before one.
func cosmosReplayGoldenModel(width int) Model {
	model := cosmosGoldenModel(width)
	model.cosmosEvents = cosmosGoldenEvents(model.cosmosNowNS, model.rows)
	model.rebuildCosmosTimeline()
	return send(model, printableKey('['))
}

func cosmosGoldenModel(width int) Model {
	model := NewModel(cosmosGoldenSnapshot(width, true))
	model.tab = TabCosmos
	return model
}

// cosmosSeededGoldenModel is the live build shape: the quiet LiveSplit row (row[2], in no
// event) draws as a zero-edge node on its own ring instead of being absent.
func cosmosSeededGoldenModel(width int) Model {
	model := NewModel(cosmosSnapshot(width, true, true))
	model.tab = TabCosmos
	return model
}

// cosmosSkyGoldenModel has the sky on: the only golden pinning comet, burst, shockwave and rail light.
func cosmosSkyGoldenModel(width int) Model {
	model := NewModel(cosmosGoldenSnapshot(width, false))
	model.tab = TabCosmos
	return model
}

// cosmosClassicGoldenModel is the sky after "o": one shared ring, no stars.
func cosmosClassicGoldenModel(width int) Model {
	model := cosmosGoldenModel(width)
	model.toggleClassicSky()
	return model
}

// "o" collapses the orbital sky into the first cosmos (no suns); a second press restores it.
func TestCosmosClassicSkyToggle(t *testing.T) {
	pressed := press(t, cosmosGoldenModel(80), printableKey('o'))
	check(t, pressed.classicSky, "o on the cosmos tab did not switch to the classic sky")
	check(t, !press(t, pressed, printableKey('o')).classicSky, "second o did not restore the orbital sky")
	orbital := cosmosGoldenModel(80).View().Content
	classic := cosmosClassicGoldenModel(80).View().Content
	check(t, strings.ContainsRune(orbital, '✹'), "orbital sky renders no ✹ sun — the fixture lost its stars")
	check(t, !strings.ContainsRune(classic, '✹'), "classic sky still renders a ✹ sun")
	check(t, orbital != classic, "switching to the classic sky changed nothing in the frame")
}

func TestAgentPaletteIsOrangeAndDistinctFromCodex(t *testing.T) {
	agent := fmt.Sprint(agentStyle.GetForeground())
	same(t, "agent foreground (vivid orange)", agent, "{251 146 60 255}")
	check(t, agent != fmt.Sprint(codexStyle.GetForeground()), "agent and Codex foregrounds are both %q", agent)
}

func TestTokyoNightOwnsTheHeaderBackground(t *testing.T) {
	configureStyles(theme.Load("tokyo-night"))
	t.Cleanup(func() { configureStyles(theme.Load("default")) })
	same(t, "Tokyo Night header background", fmt.Sprint(headerStyle.GetBackground()), "{65 72 104 255}")
}

func TestAccountMedalUsesConfigOwnedDefaultsAndFailsClosedOnMissingRosterEntry(t *testing.T) {
	configuredAccountEmojis = nil
	same(t, "default account 4 medal", accountMedal(4), "🍀")
	configuredAccountEmojis = map[int]string{1: "🥇"}
	t.Cleanup(func() { configuredAccountEmojis = nil })
	same(t, "medal of an account missing from the roster", accountMedal(2), "·")
}

func TestLaunchUnreadMedalRendersWarning(t *testing.T) {
	badges := (Model{}).rowBadges(compose.Row{Kind: compose.ResumeClaude, Account: 3, C1H: true, LaunchUnread: true})
	same(t, "unread launch badges", badges, "\x1b[38;2;253;224;71m⚠\x1b[m")
}

func TestFancyRenderNeverWrapsAtFixedWidths(t *testing.T) {
	for _, width := range []int{80, 120} {
		snapshot := fixtureSnapshot(width)
		content := NewModel(snapshot).View().Content
		lines := strings.Split(content, "\n")
		check(
			t,
			len(lines) == snapshot.Height,
			"width %d rendered %d lines, want %d",
			width,
			len(lines),
			snapshot.Height,
		)
		for index, line := range lines {
			got := lipgloss.Width(line)
			check(t, got == width, "width %d line %d has %d cells", width, index, got)
		}
	}
}

func TestHeaderSeparatesKilledEmptyAndRefreshStatus(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.KilledCount = 12
	snapshot.SuppressedCount = 153
	snapshot.Refreshing = true
	const want = " ◆ pfm   ● 4 Claude   ● 1 Codex   ↻ 2 resumable   ⚙ 1 agents                                             ·           ·  \n tabs   Chats   Stats   Limits   cosmos    tab/shift+tab                                                ·      ·✦·      \n Chats · 🥈 account 2 · ⚡ 1h · 8 rows · 12 hidden · 153 empty · ⟳ refreshing                                    ·      "
	same(t, "header", ansi.Strip(NewModel(snapshot).renderHeader(120)), want)
}

func TestRowColumnsHaveIdenticalDisplayPositions(t *testing.T) {
	names := []string{
		"RR",
		"123456789012345678901234567890",
		"123456789012345678901234567890X",
		"🚀🚀🚀🚀🚀 emoji",
		"界面列对齐测试名字",
		"\x1b[31mANSI name\x1b[0m",
	}
	var positions []int
	for _, name := range names {
		row := fixtureSnapshot(120).Rows[1]
		row.Name = name
		row.PromptCount = 37
		row.Size = 1536
		line := ansi.Strip(NewModel(fixtureSnapshot(120)).renderGroupedRow(row, false, 78, false))
		got := []int{displayIndex(line, "⬢"), displayIndex(line, "37p"), displayIndex(line, "1.5K")}
		if positions == nil {
			positions = got
			continue
		}
		check(t, slices.Equal(got, positions), "name %q columns=%v, want %v in %q", name, got, positions, line)
	}
}

// The scripted renderers share the picker's rows: plain and TSV print what
// their pickers print, and the menu answers the TSV's rows in its order.
func TestPlainTSVAndMenuRenderersShareRows(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	for _, scripted := range []struct {
		name   string
		picker func(io.Writer) Picker
		want   string
	}{
		{"plain", func(w io.Writer) Picker { return PlainPicker{Writer: w} }, RenderPlain(snapshot)},
		{"TSV", func(w io.Writer) Picker { return TSVPicker{Writer: w} }, RenderTSV(snapshot)},
	} {
		var printed bytes.Buffer
		outcome, err := scripted.picker(&printed).Pick(context.Background(), snapshot)
		check(t, err == nil && outcome.Kind == OutcomeNone, "%s outcome=%#v err=%v", scripted.name, outcome, err)
		same(t, scripted.name+" print", printed.String(), scripted.want)
	}
	// The menu answers the TSV's rows in the TSV's order, then each hidden
	// chat the listing does not already hold.
	snapshot.Rows[0].AgentStatus = "done"
	snapshot.Rows[1].AgentStatus = "blocked"
	snapshot.Rows[3].AgentStatus = "working"
	hidden := []MenuHidden{
		{Row: snapshot.Rows[4], HiddenAtMS: 1_799_900_000_000},
		{Row: compose.Row{
			Kind: compose.ResumeOpenCode, ID: "ses_hidden", Name: "Echo\ttest", Project: "lab", CWD: "/work/lab",
			PromptCount: 4, ActivityNS: 1_799_000_000_000_000_000,
		}, HiddenAtMS: 1_799_800_000_000},
	}
	menu, err := RenderMenu(snapshot, hidden)
	var answer struct {
		Rows []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"rows"`
	}
	if err != nil || json.Unmarshal(menu, &answer) != nil {
		t.Fatalf("RenderMenu() = %s, %v", menu, err)
	}
	var tsvIDs, menuIDs []string
	for _, line := range strings.Split(strings.TrimSuffix(RenderTSV(snapshot), "\n"), "\n")[1:] {
		tsvIDs = append(tsvIDs, strings.Split(line, "\t")[1])
	}
	for _, row := range answer.Rows {
		menuIDs = append(menuIDs, row.ID)
	}
	wantIDs := []string{
		"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "",
		"33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444",
		"55555555-5555-4555-8555-555555555555", "", "",
	}
	if !slices.Equal(tsvIDs, wantIDs) || !slices.Equal(menuIDs, append(slices.Clone(wantIDs), "ses_hidden")) {
		t.Fatalf("ids: tsv %q, menu %q, want %q then ses_hidden", tsvIDs, menuIDs, wantIDs)
	}
	const want = `{"contract":1,"at":1800000000000,"hiddenWindowDays":7,"rows":[` +
		`{"id":"11111111-1111-4111-8111-111111111111","kind":"live","engine":"claude","project":"alpha",` +
		`"cwd":"/work/alpha","name":"123456789012345678901234567890X","prompts":42,"activity":1799999995000,` +
		`"state":"idle","hiddenAt":0},` +
		`{"id":"22222222-2222-4222-8222-222222222222","kind":"live","engine":"codex","project":"alpha",` +
		`"cwd":"/work/alpha","name":"RR","prompts":9,"activity":1799998800000,"state":"blocked","hiddenAt":0},` +
		`{"id":"","kind":"live","engine":"claude","project":"alpha","cwd":"/work/alpha",` +
		`"name":"🚀🧭🛠️📦🧪✨ fleet","prompts":21,"activity":1799992800000,"state":"unknown","hiddenAt":0},` +
		`{"id":"33333333-3333-4333-8333-333333333333","kind":"live","engine":"claude","project":"beta",` +
		`"cwd":"/work/beta","name":"Agent 界面 needle 列对齐测试名字","prompts":7,"activity":1799906400000,` +
		`"state":"working","hiddenAt":0},` +
		`{"id":"44444444-4444-4444-8444-444444444444","kind":"resume","engine":"claude","project":"beta",` +
		`"cwd":"/work/beta","name":"Resume Claude","prompts":12,"activity":1799740800000,"state":"","hiddenAt":0},` +
		`{"id":"55555555-5555-4555-8555-555555555555","kind":"resume","engine":"codex","project":"beta",` +
		`"cwd":"/work/beta","name":"Resume Codex","prompts":4,"activity":1799654400000,"state":"","hiddenAt":0},` +
		`{"id":"","kind":"new","engine":"claude","project":"gamma","cwd":"/work/gamma","name":"New Claude chat",` +
		`"prompts":0,"activity":1799481600000,"state":"","hiddenAt":0},` +
		`{"id":"","kind":"new","engine":"codex","project":"gamma","cwd":"/work/gamma","name":"New Codex chat",` +
		`"prompts":0,"activity":1799395200000,"state":"","hiddenAt":0},` +
		`{"id":"ses_hidden","kind":"hidden","engine":"opencode","project":"lab","cwd":"/work/lab",` +
		`"name":"Echo test","prompts":4,"activity":1799000000000,"state":"","hiddenAt":1799800000000}]}` + "\n"
	if string(menu) != want {
		t.Fatalf("RenderMenu() =\n%s\nwant\n%s", menu, want)
	}
}

func quoteANSI(value string) string {
	lines := strings.Split(value, "\n")
	var output strings.Builder
	for _, line := range lines {
		fmt.Fprintln(&output, strconv.QuoteToGraphic(line))
	}
	return output.String()
}

func displayIndex(value, marker string) int {
	index := strings.Index(value, marker)
	if index < 0 {
		return -1
	}
	return lipgloss.Width(value[:index])
}

func firstDifference(want, got []byte) string {
	for index := range min(len(want), len(got)) {
		if want[index] != got[index] {
			return fmt.Sprintf("byte %d: want %#x got %#x (lengths %d/%d)",
				index, want[index], got[index], len(want), len(got))
		}
	}
	return fmt.Sprintf("lengths %d/%d", len(want), len(got))
}
