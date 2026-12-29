package ui

import (
	"errors"
	"reflect"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/spawn"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// killsInto makes snapshot's applier record every change it is handed.
func killsInto(snapshot *Snapshot) *[]KillChange {
	applied := &[]KillChange{}
	snapshot.ApplyKill = func(change KillChange) error {
		*applied = append(*applied, change)
		return nil
	}
	return applied
}

func cursorInList(model Model) bool {
	return len(model.filtered) == 0 || model.cursor >= 0 && model.cursor < len(model.filtered)
}

// A chat with no launch record resumes on its engine's remembered account and that account's cache.
func TestResumeOpensOnTheRememberedAccountAndItsCache(t *testing.T) {
	for _, test := range []struct {
		name string
		last fleetdb.LaunchMemory
		want bool
	}{
		{"configured cache when nothing is remembered", fleetdb.LaunchMemory{}, true},
		{"the remembered cache of the primary account", fleetdb.LaunchMemory{Cache1H: map[int]bool{2: false}}, false},
		{"another account's memory is not borrowed", fleetdb.LaunchMemory{Cache1H: map[int]bool{1: false}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			model := NewModel(Snapshot{
				Rows:           []compose.Row{{Kind: compose.ResumeClaude, ID: "r", Name: "r", Project: "p"}},
				PrimaryAccount: 2, AccountIDs: []int{1, 2},
				Cache1H: true, Cache1HByAccount: map[int]bool{1: true, 2: true},
				LastLaunch: test.last,
			})
			model, _, _ = enterThrough(t, model)
			result := model.Result()
			same(t, "kind", result.Kind, OutcomeSelected)
			same(t, "primary account", result.PrimaryAccount, 2)
			deep(t, "resume", result.Resume, &ResumeChoice{Account: 2, Cache1H: test.want})
		})
	}
}

func TestModelKeysKillModifiersAndCancel(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.InitialCursorID = snapshot.Rows[1].ID
	model := NewModel(snapshot)
	follow, visible := model.SelectedKey(), model.VisibleRows()
	model, command := applyKey(t, model, controlKey('r'))
	check(t, command == nil, "ctrl+r returned a command")
	same(t, "selection after ctrl+r", model.SelectedKey(), follow)
	deep(t, "rows after ctrl+r", model.VisibleRows(), visible)

	before := append([]compose.Row(nil), snapshot.Rows...)
	model = press(t, model, controlKey('x'))
	result := model.Result()
	same(t, "selection after ⌃X", model.SelectedKey(), follow)
	check(t, len(result.KillChanges) == 1 && result.KillChanges[0].Killed && result.KillChanges[0].Engine == "cx",
		"kill result = %#v", result)
	deep(t, "input snapshot rows", snapshot.Rows, before)
	// A second ⌃X unkills: the receipt keeps the final state, it does not cancel out to nothing.
	model = press(t, model, controlKey('x'))
	undo := model.Result()
	check(t, len(undo.KillChanges) == 1 && !undo.KillChanges[0].Killed, "second ⌃X did not record an unkill: %#v", undo)

	ignored, command := applyKey(t, model, controlKey('t'))
	check(t, command == nil && ignored.Result().Kind == OutcomeNone, "ctrl+t was not a no-op: %#v", ignored.Result())
	cancelled, command := applyKey(t, model, specialKey(tea.KeyEscape))
	check(t, command != nil && cancelled.Result().Kind == OutcomeCancelled, "cancel result = %#v", cancelled.Result())
}

func TestChatCursorWrapsAndIsStillOnAnEmptyList(t *testing.T) {
	model := NewModel(fixtureSnapshot(120))
	check(
		t,
		model.cursor == 0 && len(model.filtered) >= 2,
		"setup cursor=%d rows=%d",
		model.cursor,
		len(model.filtered),
	)
	last := len(model.filtered) - 1
	for _, test := range []struct {
		name string
		from []tea.KeyPressMsg
		key  rune
		want int
	}{
		{"up from the first row", nil, tea.KeyUp, last},
		{"down from the last row", []tea.KeyPressMsg{specialKey(tea.KeyEnd)}, tea.KeyDown, 0},
	} {
		moved := press(t, model, test.from...)
		same(t, test.name+": setup cursor", moved.cursor, (last-test.want)%(last+1))
		moved.actionIndex = 2
		moved, command := applyKey(t, moved, specialKey(test.key))
		check(t, command == nil, "%s returned a command", test.name)
		same(t, test.name+": cursor", moved.cursor, test.want)
		same(t, test.name+": action", moved.actionIndex, 0)
	}

	snapshot := fixtureSnapshot(120)
	snapshot.Rows = nil
	model = NewModel(snapshot)
	for _, key := range []tea.KeyPressMsg{specialKey(tea.KeyUp), specialKey(tea.KeyDown)} {
		var command tea.Cmd
		model, command = applyKey(t, model, key)
		check(t, command == nil && model.cursor == 0 && len(model.filtered) == 0,
			"empty move %q command=%v cursor=%d rows=%d", key.String(), command, model.cursor, len(model.filtered))
	}
}

func TestChatActionCarouselAndTheLaunchRowArrows(t *testing.T) {
	right, enter := specialKey(tea.KeyRight), specialKey(tea.KeyEnter)
	snapshot := fixtureSnapshot(120)
	snapshot.Rows = []compose.Row{
		{Kind: compose.NewClaude, Name: "New Claude chat", Project: "new"},
		{Kind: compose.NewCodex, Name: "New Codex chat", Project: "new"},
	}
	snapshot.MergeNewChat = true
	before := NewModel(snapshot)
	model, command := applyKey(t, before, right)
	check(t, command == nil && !model.wizard.on && model.place == before.place &&
		model.newChatEngine == pfmengine.Claude && model.actionIndex == 0,
		"→ on the idle launch row changed something (command %v, wizard %t)", command, model.wizard.on)

	snapshot.Rows = []compose.Row{{Kind: compose.LiveClaude, ID: "live", Name: "live", Project: "p", Socket: "s"}}
	snapshot.InitialCursorID = "live"
	var deactivated []compose.Row
	snapshot.ApplyDeactivate = func(row compose.Row) error {
		deactivated = append(deactivated, row)
		return nil
	}
	model, command = applyKey(t, NewModel(snapshot), right)
	check(t, command == nil && model.actionIndex == 1, "chat carousel index=%d command=%v", model.actionIndex, command)
	model, command = applyKey(t, model, enter)
	check(t, command != nil && model.Result().Kind == OutcomeReboot, "carousel Enter result=%#v", model.Result())

	model = NewModel(snapshot)
	for step := range 3 {
		model, command = applyKey(t, model, right)
		check(t, command == nil, "deactive carousel step %d returned a command", step)
	}
	model, command = applyKey(t, model, enter)
	check(
		t,
		command == nil && model.Result().Kind == OutcomeNone && len(deactivated) == 1 && deactivated[0].Socket == "s",
		"deactive Enter result=%#v command=%v deactivated=%#v",
		model.Result(),
		command,
		deactivated,
	)
	row, ok := model.selectedRow()
	check(t, ok && row.ID == "live" && !row.Kind.IsLiveSeat() && row.Socket == "",
		"deactivated row did not stay resumable under the cursor: %#v", model.VisibleRows())
}

func TestProfessorUpdateRowLeadsNewChatPersistsAcrossRefreshAndLaunchesChosenEngine(t *testing.T) {
	home := testjail.Place("/home/test/.professor")
	snapshot := Snapshot{
		Rows: []compose.Row{
			{
				Kind:    compose.ProfessorUpdate,
				ID:      "pfm-update-v0.61.2",
				Name:    "Professor v0.61.2 available — update",
				Project: ".professor",
				CWD:     home,
			},
			{Kind: compose.LiveClaude, ID: "professor-work", Name: "Professor work", Project: ".professor", CWD: home},
			{Kind: compose.NewClaude, Name: "New Claude chat", Project: "project", CWD: "/work/project"},
			{Kind: compose.NewCodex, Name: "New Codex chat", Project: "project", CWD: "/work/project"},
			{Kind: compose.NewOpenCode, Name: "New OpenCode chat", Project: "project", CWD: "/work/project"},
		},
		View:           compose.DefaultView,
		PrimaryAccount: 1, AccountIDs: []int{1},
		CodexPrimaryAccount: 2, CodexAccountIDs: []int{2},
		OpenCodePrimaryAccount: 3, OpenCodeAccountIDs: []int{3},
		MergeNewChat: true, NowNS: fixtureNowNS, Width: 120, Height: 20,
	}
	model := NewModel(snapshot)
	visible := model.VisibleRows()
	check(t, len(visible) >= 2 && visible[0].Kind == compose.ProfessorUpdate && isNewChatActionKind(visible[1].Kind),
		"visible order = %#v, want update immediately before the merged new-chat row", visible)
	model, command := applyKey(t, model, controlKey('x'))
	check(t, command == nil && len(model.Result().KillChanges) == 0, "update banner accepted hide: %#v", model.Result())
	has(t, model.killStatus, "not a chat")

	refresh := snapshot
	refresh.Rows = snapshot.Rows[1:]
	model = send(model, RefreshMsg{Snapshot: refresh})
	visible = model.VisibleRows()
	check(
		t,
		len(visible) != 0 && visible[0].Kind == compose.ProfessorUpdate,
		"refresh dropped the update row: %#v",
		visible,
	)

	model, command = applyKey(t, model, specialKey(tea.KeyRight))
	check(t, command == nil && model.newChatEngine == pfmengine.Codex, "engine after Right = %q", model.newChatEngine)
	model, command = applyKey(t, model, specialKey(tea.KeyEnter))
	result := model.Result()
	check(t, command != nil && result.Kind == OutcomeProfessorUpdate && result.Engine == pfmengine.Codex &&
		result.PrimaryAccount == 2 && result.Row.CWD == home, "update selection result=%#v command=%v", result, command)
}

// The failure row is read once before the picker opens; a refresh never carries it and must not drop it.
func TestProfessorUpdateFailureRowPersistsAcrossRefresh(t *testing.T) {
	home := testjail.Place("/home/test/.professor")
	snapshot := Snapshot{
		Rows: []compose.Row{
			{
				Kind:    compose.ProfessorUpdateFailed,
				ID:      "pfm-update-check-failed-2026-01-02T03:04:05Z",
				Name:    "failing since 2026-01-02 03:04 (network): 503",
				Project: ".professor",
				CWD:     home,
			},
			{Kind: compose.LiveClaude, ID: "professor-work", Name: "Professor work", Project: ".professor", CWD: home},
		},
		View:           compose.DefaultView,
		PrimaryAccount: 1, AccountIDs: []int{1},
		NowNS: fixtureNowNS, Width: 120, Height: 20,
	}
	refresh := snapshot
	refresh.Rows = snapshot.Rows[1:]
	visible := send(NewModel(snapshot), RefreshMsg{Snapshot: refresh}).VisibleRows()
	check(t, len(visible) == 2 && visible[0].Kind == compose.ProfessorUpdateFailed,
		"refresh dropped the update-check failure row: %#v", visible)
}

func TestProfessorUpdateBannerIsFullWidthGoldAndAnimated(t *testing.T) {
	snapshot := Snapshot{
		Rows: []compose.Row{
			{Kind: compose.ProfessorUpdate, ID: "pfm-update-v0.61.2", Name: "v0.61.2", Project: ".professor"},
			{Kind: compose.NewClaude, Name: "New Claude chat", Project: ".professor"},
			{Kind: compose.NewCodex, Name: "New Codex chat", Project: ".professor"},
			{Kind: compose.NewOpenCode, Name: "New OpenCode chat", Project: ".professor"},
		},
		View: compose.DefaultView, MergeNewChat: true, NowNS: fixtureNowNS,
		AccountIDs: []int{1}, CodexAccountIDs: []int{1}, OpenCodeAccountIDs: []int{1},
		Width: 120, Height: 20,
	}
	model := NewModel(snapshot)
	first := model.renderGroupedRow(snapshot.Rows[0], false, 118, false)
	model.nowNS += int64(500 * time.Millisecond)
	golden(
		t,
		"ui_update_banner.ansi",
		quoteANSI(first)+quoteANSI(model.renderGroupedRow(snapshot.Rows[0], false, 118, false)),
	)
}

func TestNewChatUsesOnlyPresentEnginesAndAsksTheirOwnRoster(t *testing.T) {
	left, right, enter := specialKey(tea.KeyLeft), specialKey(tea.KeyRight), specialKey(tea.KeyEnter)
	model := NewModel(Snapshot{
		Rows: []compose.Row{
			{Kind: compose.NewCodex, Name: "New Codex chat", CWD: "/work/new", Account: 7},
		},
		CodexPrimaryAccount: 7,
		CodexAccountIDs:     []int{7, 9},
		MergeNewChat:        true,
		NowNS:               fixtureNowNS,
	})
	same(t, "codex-only engine", model.newChatEngine, pfmengine.Codex)
	model = press(t, model, left)
	same(t, "single-engine carousel after ←", model.newChatEngine, pfmengine.Codex)
	selected, command := applyKey(t, press(t, model, enter, right), enter)
	check(t, command != nil && selected.Result().Row.Kind == compose.NewCodex && selected.Result().PrimaryAccount == 9,
		"Codex account step result = %#v", selected.Result())

	model = NewModel(Snapshot{
		Rows:           []compose.Row{{Kind: compose.NewClaude, Name: "New Claude chat", CWD: "/work/new", Account: 2}},
		PrimaryAccount: 2, AccountIDs: []int{2, 4},
		MergeNewChat: true, NowNS: fixtureNowNS,
	})
	same(t, "claude-only engine after →", press(t, model, right).newChatEngine, pfmengine.Claude)
}

func TestLiveSelectionKeepsBirthAccountSeparateFromSelectedAccount(t *testing.T) {
	for _, test := range []struct {
		name     string
		snapshot Snapshot
		chosen   int
	}{
		{"claude", Snapshot{Rows: []compose.Row{{Kind: compose.LiveClaude, Account: 2}}, PrimaryAccount: 4, AccountIDs: []int{2, 4}}, 4},
		{"codex", Snapshot{Rows: []compose.Row{{Kind: compose.LiveCodex, Account: 7}}, CodexPrimaryAccount: 9, CodexAccountIDs: []int{7, 9}}, 9},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.snapshot.NowNS = fixtureNowNS
			selected, command := applyKey(t, NewModel(test.snapshot), specialKey(tea.KeyEnter))
			result := selected.Result()
			check(t, command != nil, "enter returned no command")
			same(t, "birth account", result.Row.Account, test.snapshot.Rows[0].Account)
			same(t, "selected account", result.PrimaryAccount, test.chosen)
		})
	}
}

// ⌃X applies at once, so Esc cannot take a kill back; it does revert the account.
func TestCancelKeepsAppliedKills(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.PrimaryAccount = 1
	applied := killsInto(&snapshot)
	model := press(t, NewModel(snapshot), controlKey('x'))
	check(t, len(*applied) == 1 && (*applied)[0].Killed, "⌃X did not apply on the keypress: %#v", *applied)
	cancelled, command := applyKey(t, model, specialKey(tea.KeyEscape))
	check(t, command != nil, "cancel returned no quit command")
	result := cancelled.Result()
	check(t, result.Kind == OutcomeCancelled && len(result.KillChanges) == 1 && result.KillChanges[0].Killed &&
		result.PrimaryAccount == 1, "cancel result=%#v, want Cancelled, kill kept, account 1", result)
	same(t, "applies after Esc", len(*applied), 1)
}

// Hiding a live chat must not deactivate its row.
func TestHideAppliesImmediatelyWithoutEndingALiveChat(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	live := snapshot.Rows[0]
	check(t, live.Kind == compose.LiveClaude && live.Socket != "" && live.ID != "", "setup: row 0 = %#v", live)
	snapshot.Rows = []compose.Row{live}
	snapshot.InitialCursorID = live.ID
	applied := killsInto(&snapshot)
	model := press(t, NewModel(snapshot), controlKey('x'))
	check(t, len(*applied) == 1, "⌃X did not apply on the keypress: %#v", *applied)
	check(t, (*applied)[0].Live && (*applied)[0].Socket == live.Socket, "nothing to aim at: %#v", (*applied)[0])
	got := model.rows[0]
	check(t, got.Kind == live.Kind && got.Socket == live.Socket, "hidden row was deactivated: %#v", got)
}

// The applier can only end a pane it is handed: a live row carries its own, a resumable row none.
func TestToggleKilledCarriesTheRowsPaneOnlyWhenItIsLive(t *testing.T) {
	for _, row := range []compose.Row{
		{Kind: compose.LiveClaude, ID: "11111111-1111-4111-8111-111111111111", Socket: "cc-1800000000-1-1", PaneID: "%3", Name: "live claude"},
		{Kind: compose.ResumeClaude, ID: "44444444-4444-4444-8444-444444444444", Name: "resume claude"},
	} {
		t.Run(row.Name, func(t *testing.T) {
			snapshot := fixtureSnapshot(120)
			snapshot.Rows = []compose.Row{row}
			snapshot.InitialCursorID = row.ID
			applied := killsInto(&snapshot)
			press(t, NewModel(snapshot), controlKey('x'))
			check(t, len(*applied) == 1, "⌃X did not apply on the keypress: %#v", *applied)
			same(t, "socket", (*applied)[0].Socket, row.Socket)
			same(t, "pane", (*applied)[0].PaneID, row.PaneID)
		})
	}
}

// A failed ⌃X flips nothing, records nothing and says why.
func TestKillThatCannotLandLeavesTheRowAlone(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	snapshot.ApplyKill = func(KillChange) error { return errors.New("store is locked") }
	model := NewModel(snapshot)
	before := model.rows[model.filtered[model.cursor]].Killed
	model = press(t, model, controlKey('x'))
	same(t, "row killed after a failed ⌃X", model.rows[model.filtered[model.cursor]].Killed, before)
	same(t, "recorded changes", len(model.Result().KillChanges), 0)
	has(t, model.View().Content, "store is locked")
}

func TestEnterOutcomeEveryKindAndLiveReboot(t *testing.T) {
	for _, row := range fixtureSnapshot(120).Rows {
		model := NewModel(Snapshot{
			Rows: []compose.Row{row}, View: compose.AllView,
			PrimaryAccount: 3, AccountIDs: []int{1, 2, 3},
			CodexPrimaryAccount: 3, CodexAccountIDs: []int{1, 2, 3},
			Cache1H: true, NowNS: fixtureNowNS,
		})
		// A resumable chat's ⏎ walks its steps first; every other row selects at once.
		selected, command, walked := enterThrough(t, model)
		result := selected.Result()
		resumable := row.Kind.IsResumable() && row.Backend != spawn.BackendHerdr
		check(t, command != nil && walked == resumable && (result.Resume != nil) == resumable &&
			result.Kind == OutcomeSelected && compose.RowKey(result.Row) == compose.RowKey(row) &&
			result.PrimaryAccount == 3 && result.Cache1H, "%s enter command=%v result=%#v", row.Kind, command, result)

		// Reboot is ⌃O, never ⌃B: C-b is tmux's prefix and never reaches the picker.
		reboot, rebootCommand := applyKey(t, model, controlKey('o'))
		if row.Kind.IsLiveSeat() {
			check(t, rebootCommand != nil && reboot.Result().Kind == OutcomeReboot &&
				compose.RowKey(reboot.Result().Row) == compose.RowKey(row), "%s reboot=%#v", row.Kind, reboot.Result())
		} else {
			check(
				t,
				rebootCommand == nil && reboot.Result().Kind == OutcomeNone,
				"%s rebooted: %#v",
				row.Kind,
				reboot.Result(),
			)
		}
		stale, staleCommand := applyKey(t, model, controlKey('b'))
		check(
			t,
			staleCommand == nil && stale.Result().Kind == OutcomeNone,
			"%s rebooted on ⌃B: %#v",
			row.Kind,
			stale.Result(),
		)
	}
}

// A booting row's id is a crumbless socket, not a chat: ⌃X and ⌃O do nothing, Enter attaches.
func TestBootingRowIgnoresKillAndRebootButSelectsOnEnter(t *testing.T) {
	row := compose.Row{
		Kind:    compose.Booting,
		ID:      "cc-new-fixture-1",
		Socket:  "cc-new-fixture-1",
		Name:    "booting…",
		Project: "booting-project",
	}
	model := NewModel(
		Snapshot{Rows: []compose.Row{row}, View: compose.DefaultView, PrimaryAccount: 1, NowNS: fixtureNowNS},
	)
	model, command := applyKey(t, model, controlKey('x'))
	check(t, command == nil && len(model.Result().KillChanges) == 0 && !model.rows[0].Killed,
		"⌃X on a booting row was not a no-op: command=%v result=%#v", command, model.Result())
	reboot, command := applyKey(t, model, controlKey('o'))
	check(t, command == nil && reboot.Result().Kind == OutcomeNone, "⌃O was not a no-op: %#v", reboot.Result())
	selected, command := applyKey(t, model, specialKey(tea.KeyEnter))
	result := selected.Result()
	check(t, command != nil && result.Kind == OutcomeSelected && compose.RowKey(result.Row) == compose.RowKey(row),
		"Enter on a booting row = command=%v result=%#v", command, result)
}

// A stale ~/.claude-primary naming an off-roster account opens the picker on account 1.
func TestAccountsOffTheRosterFallBackToTheFirst(t *testing.T) {
	for account, want := range map[int]int{0: 1, -1: 1, 4: 1, 9: 1, 1: 1, 2: 2, 3: 3} {
		snapshot := fixtureSnapshot(120)
		snapshot.PrimaryAccount = account
		check(
			t,
			NewModel(snapshot).primary == want,
			"account %d became %d, want %d",
			account,
			NewModel(snapshot).primary,
			want,
		)
	}
}

func TestFuzzyFilterAndRefreshCursorFollow(t *testing.T) {
	snapshot := fixtureSnapshot(120)
	target := snapshot.Rows[3].ID
	snapshot.InitialCursorID = target
	model := typed(t, NewModel(snapshot), "needle")
	rows := model.VisibleRows()
	check(t, model.query.Value() == "needle" && len(rows) == 1 && rows[0].ID == target && cursorInList(model),
		"query=%q rows=%#v cursor=%d", model.query.Value(), rows, model.cursor)

	refresh := snapshot
	refresh.Rows = append([]compose.Row(nil), snapshot.Rows...)
	refresh.Rows[0], refresh.Rows[3] = refresh.Rows[3], refresh.Rows[0]
	updated, command := model.Update(RefreshMsg{Snapshot: refresh})
	check(t, command == nil, "refresh command=%v", command)
	same(t, "selection after refresh", updated.(Model).SelectedKey(), target)

	rows = typed(t, NewModel(snapshot), "agndl").VisibleRows()
	check(t, len(rows) == 1 && rows[0].ID == target, "non-contiguous fuzzy query rows=%#v", rows)
}

func TestDefaultKillRemovesRowAndKeepsValidCursor(t *testing.T) {
	snapshot := fixtureSnapshot(80)
	snapshot.View = compose.DefaultView
	snapshot.Rows = snapshot.Rows[:3]
	snapshot.InitialCursorID = snapshot.Rows[1].ID
	model := press(t, NewModel(snapshot), controlKey('x'))
	check(t, len(model.VisibleRows()) == 2 && cursorInList(model) && model.SelectedKey() != snapshot.Rows[1].ID,
		"rows=%d cursor=%d selected=%q", len(model.VisibleRows()), model.cursor, model.SelectedKey())
}

func TestTabsDefaultToChatsAndTabKeysWrap(t *testing.T) {
	model := NewModel(fixtureSnapshot(120))
	same(t, "initial tab", model.tab, TabChats)
	selected := model.SelectedKey()
	model, command := applyKey(t, model, specialKey(tea.KeyTab))
	check(t, command == nil && model.tab == TabStats && model.SelectedKey() == selected,
		"tab: tab=%d selected=%q command=%v", model.tab, model.SelectedKey(), command)
	// Entering Stats puts the focus on its subtabs, so → moves the subtab and stays on the tab.
	same(t, "entering Stats focus", model.statsFocus, StatsFocusSubtab)
	right := press(t, model, specialKey(tea.KeyRight))
	same(t, "tab after → on the subtabs", right.tab, TabStats)
	same(t, "subtab after →", right.statsSubtab, StatsDocker)
	for _, want := range []struct {
		key tea.KeyPressMsg
		tab any
	}{
		{specialKey(tea.KeyTab), TabLimits},
		{specialKey(tea.KeyTab), TabCosmos},
		{specialKey(tea.KeyTab), TabChats},
		{tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}), TabCosmos},
	} {
		model = press(t, model, want.key)
		check(
			t,
			reflect.DeepEqual(any(model.tab), want.tab),
			"%s: tab = %d, want %v",
			want.key.String(),
			model.tab,
			want.tab,
		)
	}
}

func TestNativeLifecycleUsesBackendAwareAppliers(t *testing.T) {
	row := compose.Row{
		Kind:    compose.LiveClaude,
		ID:      "native",
		Name:    "NATIVE",
		Backend: "herdr",
		Socket:  "/fixture/herdr.sock",
		PaneID:  "w6:p3",
	}
	for _, action := range []string{"kill", "reboot", "reboot-menu", "deactivate"} {
		t.Run(action, func(t *testing.T) {
			model := NewModel(Snapshot{Rows: []compose.Row{row}})
			kills, stops := 0, 0
			model.applyKill = func(change KillChange) error {
				kills++
				check(t, change.Socket == row.Socket && change.PaneID == row.PaneID && change.ID == row.ID,
					"kill lost the native address: %+v", change)
				return nil
			}
			model.applyDeactivate = func(got compose.Row) error {
				stops++
				same(t, "stopped pane", got.PaneID, row.PaneID)
				return nil
			}
			switch action {
			case "kill":
				model.toggleKilled()
				check(t, kills == 1 && len(model.killChanges) == 1 && model.rows[0].Killed,
					"kill not applied: calls=%d status=%q", kills, model.killStatus)
				return
			case "deactivate":
				model.deactivate(row)
				check(
					t,
					stops == 1 && len(model.rows) == 1 && !model.rows[0].Kind.IsLiveSeat() &&
						model.rows[0].PaneID == "",
					"deactivate not applied: calls=%d status=%q",
					stops,
					model.killStatus,
				)
				return
			case "reboot":
				model = press(t, model, controlKey('o'))
			case "reboot-menu":
				model.actionIndex = 1
				model = press(t, model, specialKey(tea.KeyEnter))
			}
			check(t, model.outcome == OutcomeReboot && model.outcomeRow.PaneID == row.PaneID,
				"reboot outcome=%v row=%+v", model.outcome, model.outcomeRow)
		})
	}
}

func TestNativeDeactivationKeepsSiblingPaneAfterRefresh(t *testing.T) {
	a := compose.Row{
		Kind:    compose.LiveClaude,
		ID:      "a",
		Name:    "A",
		Backend: "herdr",
		Socket:  "/fixture/herdr.sock",
		PaneID:  "w1:p1",
	}
	b := a
	b.ID, b.Name, b.PaneID = "b", "B", "w1:p2"
	model := NewModel(Snapshot{Rows: []compose.Row{a, b}, ApplyDeactivate: func(compose.Row) error { return nil }})
	model.deactivate(a)
	model.applyRefresh(Snapshot{Rows: []compose.Row{a, b}})
	rows := model.VisibleRows()
	var live []string
	for _, row := range rows {
		if row.Kind.IsLiveSeat() {
			live = append(live, row.ID)
		}
	}
	check(
		t,
		len(rows) == 2 && len(live) == 1 && live[0] == b.ID,
		"native deactivate hid sibling or revived the stopped pane: %+v",
		rows,
	)
}
