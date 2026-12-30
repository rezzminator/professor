package compose

import (
	"reflect"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// placed roots a fixture path in the jail.
var placed = testjail.Place

func transcript(id, path, cwd, name string, size, prompts, modified int64) store.Transcript {
	return store.Transcript{
		UUID: id, Path: path, Size: size, MTimeNS: modified, CWD: cwd,
		CustomTitle: name, FirstPrompt: name, LastPrompt: name, PromptCount: prompts,
	}
}

// claudeChat is a transcript filed under account's store, working in /work/{project}.
func claudeChat(account, id, project, name string, size, prompts, modified int64) store.Transcript {
	return transcript(id, placed("/accounts/"+account+"/projects/"+project+"/"+id+".jsonl"),
		placed("/work/"+project), name, size, prompts, modified)
}

func rollout(path, id, cwd, prompt string, size, modified, prompts int64) store.Rollout {
	return store.Rollout{
		ID: id, Path: placed(path), Size: size, MTimeNS: modified, CWD: placed(cwd),
		UserThread: true, FirstPrompt: prompt, PromptCount: prompts,
	}
}

func pane(socket, id string) gather.ProbePane {
	return gather.ProbePane{Socket: socket, PaneID: id}
}

func crumb(socket, paneID, path string) gather.Crumb {
	name := socket
	if paneID != "" {
		name += "." + paneID
	}
	return gather.Crumb{Filename: name, Socket: socket, PaneID: paneID, TranscriptPath: path}
}

func fixtureClaudeSeats() []ClaudeSeat {
	return []ClaudeSeat{
		{Account: 1, ConfigDir: placed("/accounts/1")},
		{Account: 2, ConfigDir: placed("/accounts/2")},
		{Account: 3, ConfigDir: placed("/accounts/3")},
	}
}

func rowsWhere(rows []Row, keep func(Row) bool) []Row {
	var result []Row
	for index := range rows {
		if keep(rows[index]) {
			result = append(result, rows[index])
		}
	}
	return result
}

func rowByID(rows []Row, id string) (Row, bool) {
	found := rowsWhere(rows, func(row Row) bool { return row.ID == id })
	if len(found) == 0 {
		return Row{}, false
	}
	return found[0], true
}

func mustRow(t *testing.T, rows []Row, id string) Row {
	t.Helper()
	row, found := rowByID(rows, id)
	if !found {
		t.Fatalf("row %q missing: %+v", id, rows)
	}
	return row
}

func mustNotRow(t *testing.T, rows []Row, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if row, found := rowByID(rows, id); found {
			t.Fatalf("row %q listed: %+v", id, row)
		}
	}
}

// onlyRow is the one row keep matches; any other count fails.
func onlyRow(t *testing.T, rows []Row, keep func(Row) bool) Row {
	t.Helper()
	found := rowsWhere(rows, keep)
	if len(found) != 1 {
		t.Fatalf("matching rows = %+v, want exactly one (of %+v)", found, rows)
	}
	return found[0]
}

func rowsByKind(rows []Row, kind Kind) []Row {
	return rowsWhere(rows, func(row Row) bool { return row.Kind == kind })
}

func ofKind(kind Kind) func(Row) bool { return func(row Row) bool { return row.Kind == kind } }

func rowIDs(rows []Row) []string {
	var ids []string
	for index := range rows {
		if rows[index].ID != "" {
			ids = append(ids, rows[index].ID)
		}
	}
	slices.Sort(ids)
	return ids
}

func idNumber(prefix string, number int) string {
	const digits = "0123456789"
	return prefix + "-" + string([]byte{digits[(number/10)%10], digits[number%10]})
}

func want[T any](t *testing.T, what string, got, expected T) {
	t.Helper()
	if !reflect.DeepEqual(got, expected) {
		t.Errorf("%s = %+v, want %+v", what, got, expected)
	}
}

func fixtureInput(view View) Input {
	killedBaseline, staleBaseline := int64(3), int64(4)
	bg := store.Transcript{
		UUID: "bg", Path: placed("/accounts/1/projects/beta/bg.jsonl"), Size: 100, MTimeNS: 600,
		CWD: placed("/work/beta"), CustomTitle: "BG Twin", PromptCount: 2, IsBG: true,
	}
	agent := store.Transcript{
		UUID: "agent", Path: placed("/accounts/3/projects/agents/agent.jsonl"), MTimeNS: 1100,
		CWD: placed("/work/agents"), CustomTitle: "Worker", IsBG: true,
	}
	transcripts := []store.Transcript{
		claudeChat("1", "live-socket", "alpha", "Socket Live", 100, 5, 900),
		claudeChat("2", "pane", "alpha", "Pane Wins", 200, 7, 1000),
		claudeChat("1", "killed", "beta", "Killed", 100, 3, 800),
		claudeChat("1", "grown", "gamma", "Grown Killed", 100, 5, 700),
		bg,
		claudeChat("1", "zero", "beta", "Zero", 0, 0, 500),
		claudeChat("1", "promptless", "delta", "Promptless", 100, 0, 400),
		agent,
		claudeChat("1", "resume", "newest", "Resume", 100, 4, 1200),
	}
	codex := func(id, cwd, prompt string, size, modified, prompts int64) store.Rollout {
		return rollout("/codex/sessions/rollout-2026-01-01T00-00-00-"+id+".jsonl",
			id, cwd, prompt, size, modified, prompts)
	}
	subagent := rollout("/codex/sessions/subagents/rollout-cx-subagent.jsonl",
		"cx-subagent", "/work/sub", "Subagent", 100, 2000, 1)
	subagent.UserThread = false
	rollouts := []store.Rollout{
		codex("cx-live", "/work/codex", "Codex live fallback", 300, 1300, 8),
		codex("cx-resume", "/work/beta", "Codex Resume", 250, 650, 6),
		codex("cx-killed", "/work/beta", "Codex Killed", 150, 550, 2),
		subagent,
	}
	livePane := func(socket, session, id string) gather.ProbePane {
		return gather.ProbePane{Socket: socket, SessionName: session, PaneID: id}
	}
	old := livePane("cc-100-1-1", "cc-old", "%1")
	old.PaneTitle = "Claude Code"
	titled := livePane("cc-200-1-1", "cc-pane", "%2")
	titled.PaneTitle, titled.Attached = "Pane title", true
	return Input{
		Transcripts: transcripts,
		Rollouts:    rollouts,
		CxNames:     map[string]string{"cx-live": "Codex Live"},
		Killed: []store.Killed{
			{ID: "killed", Engine: "cc", BaselinePrompts: &killedBaseline},
			// Prompt count 5 passed this /clear baseline, so the row is visible again.
			{ID: "grown", Engine: "cc", BaselinePrompts: &staleBaseline},
			{ID: "cx-killed", Engine: "cx"},
		},
		ClaudeSeats: fixtureClaudeSeats(),
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{
				old, titled, livePane("cx-300-1-1", "cx-live", "%3"), livePane("cc-400-1-1", "agent", "%4"),
			},
			Crumbs: []gather.Crumb{
				crumb("cc-100-1-1", "", transcripts[0].Path),
				crumb("cc-200-1-1", "", transcripts[0].Path),
				crumb("cc-200-1-1", "%2", transcripts[1].Path),
			},
			Codex: []gather.LiveCodex{{PID: 300, Socket: "cx-300-1-1", PaneID: "%3", RolloutPath: rollouts[0].Path}},
			ClaudeProcesses: []gather.ClaudeProcess{
				{PID: 100, Socket: "cc-100-1-1", PaneID: "%1"},
				{PID: 200, Socket: "cc-200-1-1", PaneID: "%2"},
				{PID: 400, Socket: "cc-400-1-1", PaneID: "%4"},
			},
			Agents: []gather.Agent{{
				PID: 400, Socket: "cc-400-1-1", PaneID: "%4", SessionID: "agent", ConfigDir: placed("/accounts/3"),
			}},
		},
		Options: Options{
			View: view, CurrentDir: placed("/work/alpha"), CurrentSocket: "cc-200-1-1", PrimaryAccount: 2,
			CodexAccountIDs: []int{1}, PrimaryCodexAccount: 1, NowNS: 5000,
		},
	}
}

func splitFixtureInput() Input {
	splitOne := claudeChat("1", "split-one", "split", "One", 100, 2, 100)
	splitTwo := claudeChat("2", "split-two", "split", "Two", 250, 3, 200)
	duplicate := claudeChat("1", "duplicate", "dup", "Duplicate", 500, 8, 300)
	baseline := int64(100)
	first, second := pane("cc-100-1-1", "%1"), pane("cc-100-1-1", "%2")
	first.PaneTitle, second.PaneTitle = "one", "two"
	return Input{
		Transcripts: []store.Transcript{splitOne, splitTwo, duplicate},
		Killed: []store.Killed{
			{ID: "split-one", Engine: "cc", BaselinePrompts: &baseline},
			{ID: "split-two", Engine: "cc", BaselinePrompts: &baseline},
		},
		ClaudeSeats: fixtureClaudeSeats(),
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{first, second, pane("cc-200-1-1", "%3"), pane("cc-300-1-1", "%4")},
			Crumbs: []gather.Crumb{
				crumb("cc-100-1-1", "%1", splitOne.Path),
				crumb("cc-100-1-1", "%2", splitTwo.Path),
				crumb("cc-200-1-1", "", duplicate.Path),
				crumb("cc-300-1-1", "", duplicate.Path),
			},
			ClaudeProcesses: []gather.ClaudeProcess{
				{Socket: "cc-200-1-1", PaneID: "%3"},
				{Socket: "cc-300-1-1", PaneID: "%4"},
			},
		},
		Options: Options{CurrentDir: placed("/work/split")},
	}
}

// capsFixtureInput holds 35 eligible Claude chats and 20 Codex ones, beside one of each kind the default
// view hides: killed (newest of all), background, never used.
func capsFixtureInput() Input {
	input := Input{ClaudeSeats: fixtureClaudeSeats(), Options: Options{CurrentDir: placed("/work/caps")}}
	for index := range 35 {
		input.Transcripts = append(input.Transcripts, claudeChat(
			"1", idNumber("claude", index), "caps", idNumber("Claude", index), 100, 1, int64(index+1)))
	}
	bg := claudeChat("1", "claude-bg", "caps", "Background", 100, 1, 0)
	bg.IsBG = true
	input.Transcripts = append(input.Transcripts, bg,
		claudeChat("1", "claude-killed", "caps", "Killed", 100, 1, 100),
		claudeChat("1", "claude-empty", "caps", "", 0, 0, 0))
	input.Killed = []store.Killed{{ID: "claude-killed", Engine: pfmengine.Claude}}
	for index := range 20 {
		id := idNumber("codex", index)
		input.Rollouts = append(input.Rollouts, rollout(
			"/codex/"+id+".jsonl", id, "/work/caps", idNumber("Codex", index), 100, int64(index+1), 1))
	}
	return input
}

func TestPromptBaselineKillLiftsButPermanentKillDoesNot(t *testing.T) {
	baseline := int64(2)
	chat := claudeChat("1", "clear-killed", "clear", "Clear killed", 100, 3, 1000)
	input := Input{
		Transcripts: []store.Transcript{chat},
		Killed:      []store.Killed{{ID: "clear-killed", Engine: pfmengine.Claude, BaselinePrompts: &baseline}},
		Options:     Options{View: DefaultView},
	}
	mustRow(t, Compose(input).Rows, chat.UUID)
	input.Killed[0].BaselinePrompts = nil
	mustNotRow(t, Compose(input).Rows, chat.UUID)
}

func TestCrumbPrecedenceAndSocketTrust(t *testing.T) {
	input := fixtureInput(DefaultView)
	output := Compose(input)
	type address struct {
		Kind   Kind
		Socket string
	}
	for id, expected := range map[string]address{
		"pane":        {LiveClaude, "cc-200-1-1"}, // the pane crumb wins
		"live-socket": {LiveClaude, "cc-100-1-1"}, // a socket crumb with a live process is trusted
	} {
		row := mustRow(t, output.Rows, id)
		want(t, id, address{row.Kind, row.Socket}, expected)
	}

	// A socket crumb with no Claude process behind it is not.
	distrusted := claudeChat("1", "gone", "gone", "Stale socket crumb", 10, 1, 1400)
	input.Transcripts = append(input.Transcripts, distrusted)
	input.Snapshot.Panes = append(input.Snapshot.Panes, pane("cc-500-1-1", "%5"))
	input.Snapshot.Crumbs = append(input.Snapshot.Crumbs, crumb("cc-500-1-1", "", distrusted.Path))
	row := mustRow(t, Compose(input).Rows, "gone")
	want(t, "gone", address{row.Kind, row.Socket}, address{ResumeClaude, ""})
}

type liveFacts struct {
	Kind    Kind
	Project string
	Prompts int64
}

func factsOf(t *testing.T, rows []Row, id string) liveFacts {
	t.Helper()
	row := mustRow(t, rows, id)
	return liveFacts{row.Kind, row.Project, row.PromptCount}
}

func TestLiveEnrichmentJoinsByIdentityAcrossPathAliases(t *testing.T) {
	claude := transcript("aliased-claude", placed("/canonical/projects/live/aliased-claude.jsonl"),
		placed("/work/proja"), "Aliased Claude", 900, 37, 1200)
	codex := rollout("/canonical/codex/rollout-2026-01-01T00-00-00-019f-live-codex.jsonl",
		"019f-live-codex", "/work/projb-fe", "Aliased Codex", 800, 1300, 21)
	output := Compose(Input{
		Transcripts: []store.Transcript{claude},
		Rollouts:    []store.Rollout{codex},
		Snapshot: gather.Snapshot{
			Panes:  []gather.ProbePane{pane("cc-1-2-3", "%1"), pane("cx-4-5-6", "%2")},
			Crumbs: []gather.Crumb{crumb("cc-1-2-3", "%1", "/alias/projects/live/aliased-claude.jsonl")},
			Codex: []gather.LiveCodex{{
				Socket: "cx-4-5-6", PaneID: "%2",
				RolloutPath: "/alias/codex/rollout-2026-01-01T00-00-00-019f-live-codex.jsonl",
			}},
		},
		Options: Options{View: AllView, CurrentDir: placed("/work/projd")},
	})
	want(t, "aliased Claude", factsOf(t, output.Rows, claude.UUID), liveFacts{LiveClaude, "proja", 37})
	want(t, "aliased Codex", factsOf(t, output.Rows, codex.ID), liveFacts{LiveCodex, "projb-fe", 21})
}

func TestLiveProjectFallsBackToPaneCurrentPath(t *testing.T) {
	seat := pane("cc-7-8-9", "%7")
	seat.CurrentPath = placed("/work/proja")
	output := Compose(Input{
		Snapshot: gather.Snapshot{
			Panes:  []gather.ProbePane{seat},
			Crumbs: []gather.Crumb{crumb("cc-7-8-9", "%7", "/missing/zero-prompt.jsonl")},
		},
		Options: Options{View: AllView, CurrentDir: placed("/work/projd")},
	})
	want(t, "pane-path row", factsOf(t, output.Rows, "zero-prompt"), liveFacts{LiveClaude, "proja", 0})
}

func TestSplitMergeAndNewestServerCollapse(t *testing.T) {
	output := Compose(splitFixtureInput())
	split := onlyRow(t, output.Rows, ofKind(LiveSplit))
	if split.Name != "One+Two" || split.Size != 350 || split.PromptCount != 5 || split.SplitCount != 2 ||
		split.Killed || len(split.Accounts) != 0 {
		t.Fatalf("merged split = %#v", split)
	}
	collapsed := mustRow(t, output.Rows, "duplicate")
	if collapsed.Kind != LiveClaude || collapsed.Socket != "cc-300-1-1" || collapsed.ServerCount != 2 {
		t.Fatalf("collapsed duplicate = %#v", collapsed)
	}
}

func TestPermanentAndPromptBaselineKillsAcrossViews(t *testing.T) {
	defaults := Compose(fixtureInput(DefaultView)).Rows
	mustNotRow(t, defaults, "killed", "cx-killed")
	mustRow(t, defaults, "grown")

	killed := Compose(fixtureInput(KilledView)).Rows
	want(t, "killed row IDs", rowIDs(killed), []string{"cx-killed", "killed"})
	if untagged := rowsWhere(killed, func(row Row) bool { return !row.Killed }); len(untagged) != 0 {
		t.Fatalf("KilledView rows not tagged killed: %+v", untagged)
	}

	all := Compose(fixtureInput(AllView)).Rows
	for _, id := range []string{"bg", "zero", "promptless", "killed", "grown", "cx-killed"} {
		mustRow(t, all, id)
	}
}

func TestBGAndEmptySuppressionNeverKillsAgent(t *testing.T) {
	output := Compose(fixtureInput(DefaultView))
	mustNotRow(t, output.Rows, "bg", "zero", "promptless")
	agent := mustRow(t, output.Rows, "agent")
	if agent.Kind != Agent || !agent.BG || agent.Size != 0 || agent.PromptCount != 0 {
		t.Fatalf("empty bg agent = %#v", agent)
	}
	want(t, "header counts killed/empty", [2]int{output.KilledCount, output.SuppressedCount}, [2]int{2, 3})
}

// A crumbless-live entry is one Booting row: listed by default though empty, and no kill keyed on its socket
// reaches it, since that id stops meaning anything once the crumb lands.
func TestBootingRowSurfacesFromCrumblessLiveAndResistsHiding(t *testing.T) {
	output := Compose(Input{
		Snapshot: gather.Snapshot{CrumblessLive: []gather.CrumblessLive{{
			Socket: "cc-new-fixture-1", SessionName: "cc-new-fixture-1", WindowID: "@1",
			WindowName: "Promptless worker", PaneID: "%1", PID: 900, CWD: placed("/work/booting-project"),
		}}},
		Killed:  []store.Killed{{ID: "cc-new-fixture-1", Engine: "cc"}},
		Options: Options{View: DefaultView, CurrentDir: placed("/work/projd")},
	})
	row := mustRow(t, output.Rows, "cc-new-fixture-1")
	if row.Kind != Booting || row.Socket != "cc-new-fixture-1" || row.PaneID != "%1" ||
		row.Name != "Promptless worker" || row.Project != "booting-project" ||
		row.CWD != placed("/work/booting-project") || row.Killed {
		t.Fatalf("booting row = %#v", row)
	}
	want(t, "killed count", output.KilledCount, 0)
}

// A booting row's given name is its launch window name only.
func TestBootingRowGivenName(t *testing.T) {
	for _, test := range []struct{ window, session, shown, given string }{
		{"Promptless worker", "cc-new-fixture-1", "Promptless worker", "Promptless worker"},
		{"Codex", "cc-new-fixture-1", "Codex", ""},
		{"", "work", "work", ""},
		{"", "cc-new-fixture-1", "booting…", ""},
	} {
		output := Compose(Input{
			Snapshot: gather.Snapshot{CrumblessLive: []gather.CrumblessLive{{
				Socket: "cc-new-fixture-1", SessionName: test.session, WindowName: test.window, PaneID: "%1", PID: 900,
			}}},
			Options: Options{View: DefaultView},
		})
		row := mustRow(t, output.Rows, "cc-new-fixture-1")
		if got := [2]string{row.Name, row.GivenName()}; got != [2]string{test.shown, test.given} {
			t.Errorf("window %q session %q: name and given name = %q, want %q and %q",
				test.window, test.session, got, test.shown, test.given)
		}
	}
}

func TestLiveCodexRequiresProcessAndCurrentPane(t *testing.T) {
	noProcess := fixtureInput(AllView)
	noProcess.Snapshot.Codex = nil
	rows := Compose(noProcess).Rows
	mustRow(t, rows, "cx-live")
	if stayed := rowsWhere(
		rows,
		func(row Row) bool { return row.ID == "cx-live" && row.Kind == LiveCodex },
	); len(
		stayed,
	) != 0 {
		t.Fatalf("socket-only rollout stayed live: %+v", stayed)
	}

	noPane := fixtureInput(AllView)
	noPane.Snapshot.Panes = slices.DeleteFunc(noPane.Snapshot.Panes, func(p gather.ProbePane) bool {
		return p.Socket == "cx-300-1-1"
	})
	row := mustRow(t, Compose(noPane).Rows, "cx-live")
	if row.Kind != ResumeCodex || row.Socket != "" {
		t.Fatalf("fd-walk process with vanished pane = %#v", row)
	}
}

func TestNaturalProjectOrderAndProjectDirTarget(t *testing.T) {
	input := fixtureInput(DefaultView)
	output := Compose(input)
	if len(output.ProjectOrder) < 3 {
		t.Fatalf("ProjectOrder = %q, want several blocks", output.ProjectOrder)
	}
	for _, row := range output.Rows[:2] {
		if row.Project != output.ProjectOrder[0] || row.CWD != output.ProjectDirs[output.ProjectOrder[0]] {
			t.Fatalf("new row has stale launch target: %#v", row)
		}
	}
	want(t, "PWD-seeded ProjectDirs[alpha]", output.ProjectDirs["alpha"], placed("/work/alpha"))
	again := Compose(input)
	if !reflect.DeepEqual(output.Rows, again.Rows) || output.KilledCount != again.KilledCount ||
		output.SuppressedCount != again.SuppressedCount {
		t.Fatal("composition is not deterministic for identical input")
	}
}

// A live Codex seat: a process resolved to its thread id (a paginated conversation writes no rollout file),
// in a pane of its own.
func codexSeat(pid int, socket, paneID, thread, cwd string) gather.Snapshot {
	return gather.Snapshot{
		Codex: []gather.LiveCodex{{PID: pid, Socket: socket, PaneID: paneID, ThreadID: thread}},
		Panes: []gather.ProbePane{{Socket: socket, SessionName: socket, PaneID: paneID, CurrentPath: placed(cwd)}},
	}
}

// A live Codex seat is one row keyed on its thread id, so it is killable and never listed again as a resume
// row; live, it is exempt from the emptiness test but not from the background one.
func TestLiveCodexSeatRows(t *testing.T) {
	const thread = "019fed79-74c9-7c62-a224-4581ba81d4f6"
	paginated := rollout("/codex/sessions/"+thread+".jsonl", thread, "/work/proja", "paginated first prompt",
		0, 1_700_000_000_000_000_000, 1)
	paginated.LineageRoot = thread
	type codexRow struct {
		Kind    Kind
		ID      string
		Prompts int64
		CWD     string
	}
	proja := []codexRow{{LiveCodex, thread, 1, placed("/work/proja")}}
	for _, test := range []struct {
		name     string
		view     View
		rollouts []store.Rollout
		killed   []store.Killed
		cwd      string
		want     []codexRow
	}{
		{name: "no rollout file", view: AllView, rollouts: []store.Rollout{paginated}, cwd: "/work/proja", want: proja},
		{
			name: "killed by its id", view: DefaultView, rollouts: []store.Rollout{paginated}, cwd: "/work/proja",
			killed: []store.Killed{{ID: thread, Engine: pfmengine.Codex}},
		},
		{
			name: "never indexed, no prompts", view: DefaultView, cwd: "/work/paginated",
			want: []codexRow{{LiveCodex, thread, 0, placed("/work/paginated")}},
		},
		{
			name: "machine-spawned stays suppressed", view: DefaultView, cwd: "/work/machine",
			rollouts: []store.Rollout{{ID: thread, UserThread: true, IsBG: true}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := Compose(Input{
				Rollouts: test.rollouts,
				Killed:   test.killed,
				Snapshot: codexSeat(300, "cx-300-1-1", "%3", thread, test.cwd),
				Options:  Options{View: test.view},
			})
			var got []codexRow
			for _, row := range output.Rows {
				if row.Kind == LiveCodex || row.Kind == ResumeCodex {
					got = append(got, codexRow{row.Kind, row.ID, row.PromptCount, row.CWD})
				}
			}
			want(t, "Codex rows", got, test.want)
		})
	}
}

// lineageRollout is one file of a resumed Codex conversation: parent is the session_id it names.
func lineageRollout(day, id, parent, prompt string, size, prompts int64) store.Rollout {
	result := rollout("/codex/sessions/rollout-2026-01-"+day+"T00-00-00-"+id+".jsonl",
		id, "/work/proja", prompt, size, size, prompts)
	result.SessionID = parent
	return result
}

// An older writer killed the RAW id of whatever file the process held, a resumed child's, never the root
// compose keys the row on: the read side honors it.
func TestKillOnAnyLineageMemberKillsTheWholeRow(t *testing.T) {
	input := Input{
		Rollouts: []store.Rollout{
			lineageRollout("01", "root-thread", "root-thread", "root prompt", 100, 1),
			lineageRollout("02", "child-thread", "root-thread", "root prompt", 200, 2),
		},
		Options: Options{View: DefaultView},
	}
	mustRow(t, Compose(input).Rows, "root-thread")

	input.Killed = []store.Killed{{ID: "child-thread", Engine: pfmengine.Codex}}
	mustNotRow(t, Compose(input).Rows, "root-thread")

	input.Options.View = KilledView
	rows := Compose(input).Rows
	if row := mustRow(t, rows, "root-thread"); !row.Killed {
		t.Fatalf("KilledView lost the child-keyed kill: %#v", rows)
	}
	mustNotRow(t, rows, "child-thread")
}

// A name two hops up, at the root, still names the row; the newest member drives everything else.
func TestDeepCodexLineageNamesFromItsRoot(t *testing.T) {
	leaf := lineageRollout("03", "leaf-thread", "mid-thread", "leaf prompt", 300, 3)
	rollouts := []store.Rollout{
		lineageRollout("01", "root-thread", "root-thread", "root prompt", 100, 1),
		lineageRollout("02", "mid-thread", "root-thread", "mid prompt", 200, 2),
		leaf,
	}
	named := func(id, name string) Row {
		t.Helper()
		output := Compose(
			Input{Rollouts: rollouts, CxNames: map[string]string{id: name}, Options: Options{View: AllView}},
		)
		row := mustRow(t, output.Rows, "root-thread")
		want(t, "name of the chain named at "+id, row.Name, name)
		return row
	}
	row := named("root-thread", "Root Name")
	if row.Path != leaf.Path || row.CWD != leaf.CWD || row.Size != leaf.Size ||
		row.PromptCount != leaf.PromptCount || row.ActivityNS != leaf.MTimeNS {
		t.Fatalf("row lost the newest member's own fields: %#v", row)
	}
	named("mid-thread", "Mid Name")
}
