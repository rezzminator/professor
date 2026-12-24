package compose

import (
	"errors"
	"slices"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestHerdrSeatsUseCanonicalEligibility(t *testing.T) {
	for _, tc := range []struct {
		name       string
		view       View
		label      string
		bg         bool
		kill       bool
		baseline   *int64
		prompts    int64
		wantRows   int
		wantKilled bool
	}{
		{name: "live default", label: "REVIEW", wantRows: 1},
		{name: "live killed", view: KilledView, label: "REVIEW"},
		{name: "label hidden", label: "_KILL_REVIEW"},
		{name: "label killed", view: KilledView, label: "_KILL_REVIEW", wantRows: 1, wantKilled: true},
		{name: "label all", view: AllView, label: "_KILL_REVIEW", wantRows: 1, wantKilled: true},
		{name: "stored hidden", label: "REVIEW", kill: true},
		{name: "stored killed", view: KilledView, label: "REVIEW", kill: true, wantRows: 1, wantKilled: true},
		{name: "baseline lifts", label: "REVIEW", kill: true, baseline: new(int64(1)), prompts: 2, wantRows: 1},
		{name: "baseline holds", view: KilledView, label: "REVIEW", kill: true, baseline: new(int64(1)), prompts: 1, wantRows: 1, wantKilled: true},
		{name: "background", label: "REVIEW", bg: true},
		{name: "background all", view: AllView, label: "REVIEW", bg: true, wantRows: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := Input{
				Options: Options{View: tc.view},
				Transcripts: []store.Transcript{
					{
						UUID:        "sid1",
						Path:        testjail.Place("/jail/session.jsonl"),
						CustomTitle: "INDEX",
						IsBG:        tc.bg,
						PromptCount: tc.prompts,
					},
				},
				HerdrSeats: []gather.HerdrSeat{{Seat: fleetdb.Seat{
					SeatID: "seat1", SessionID: "sid1", Engine: "cc", Backend: "herdr", State: "live",
					Name: tc.label, HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p3",
				}}},
			}
			if tc.kill {
				input.Killed = []store.Killed{{ID: "sid1", Engine: "cc", BaselinePrompts: tc.baseline}}
			}
			output := Compose(input)
			if len(output.Rows) != tc.wantRows {
				t.Fatalf("native rows=%+v, want %d", output.Rows, tc.wantRows)
			}
			if len(output.Rows) != 0 {
				row := output.Rows[0]
				if row.SeatID != "seat1" || row.Path != input.Transcripts[0].Path || row.Killed != tc.wantKilled ||
					row.BG != tc.bg {
					t.Fatalf("canonical native metadata=%+v", row)
				}
			}
		})
	}
}

func TestHerdrSeatsKeepDistinctAddressesAndTranscriptMetadata(t *testing.T) {
	input := Input{
		Options: Options{View: AllView},
		Transcripts: []store.Transcript{{
			UUID: "shared", Path: testjail.Place("/jail/shared.jsonl"), PromptCount: 3, Size: 42,
			CWD: testjail.Place("/jail/work/lantern/.worktrees/demo"),
		}},
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{{Socket: "cc-1-2-3", PaneID: "%0"}},
			Crumbs: []gather.Crumb{
				{
					Filename:       "cc-1-2-3.%0",
					TranscriptPath: testjail.Place("/jail/shared.jsonl"),
					Socket:         "cc-1-2-3",
					PaneID:         "%0",
				},
			},
			ClaudeProcesses: []gather.ClaudeProcess{{Socket: "cc-1-2-3"}},
		},
		HerdrSeats: []gather.HerdrSeat{
			{
				Seat: fleetdb.Seat{
					SeatID:      "native1",
					SessionID:   "shared",
					Engine:      "cc",
					Backend:     "herdr",
					State:       "live",
					HerdrSocket: testjail.Place("/jail/herdr.sock"),
					HerdrPane:   "w6:p3",
				},
				Err: errors.New("HERDR UNREACHABLE first socket"),
			},
			{
				Seat: fleetdb.Seat{
					SeatID:      "native2",
					SessionID:   "shared",
					Engine:      "cc",
					Backend:     "herdr",
					State:       "live",
					HerdrSocket: testjail.Place("/jail/herdr.sock"),
					HerdrPane:   "w6:p4",
				},
				// The pane's directory is its supervisor's, opened in the home directory.
				CWD: testjail.Place("/jail"),
			},
			{
				Seat: fleetdb.Seat{
					SeatID:      "native3",
					SessionID:   "unrecorded",
					Engine:      "cc",
					Backend:     "herdr",
					State:       "live",
					HerdrSocket: testjail.Place("/jail/herdr.sock"),
					HerdrPane:   "w6:p5",
				},
				CWD: testjail.Place("/jail/work/orchard"),
			},
		},
	}
	output := Compose(input)
	if len(output.Rows) != 4 {
		t.Fatalf("rows=%+v; want original tmux seat and three native seats", output.Rows)
	}
	bySeat := map[string]Row{}
	for _, row := range output.Rows {
		bySeat[row.SeatID] = row
		if row.SeatID == "native3" {
			continue
		}
		if row.ID != "shared" || row.Path != testjail.Place("/jail/shared.jsonl") || row.PromptCount != 3 ||
			row.Size != 42 {
			t.Fatalf("session metadata lost: %+v", row)
		}
	}
	if bySeat[""].Socket != "cc-1-2-3" || bySeat["native1"].PaneID != "w6:p3" || bySeat["native2"].PaneID != "w6:p4" ||
		bySeat["native1"].BackendError == "" ||
		bySeat["native2"].BackendError != "" {
		t.Fatalf("seat address or error lost: %+v", bySeat)
	}
	// The chat's own record names where it runs; a chat with none takes its pane's.
	if bySeat["native2"].CWD != testjail.Place("/jail/work/lantern/.worktrees/demo") ||
		bySeat["native3"].CWD != testjail.Place("/jail/work/orchard") {
		t.Fatalf(
			"row directories native2 %q native3 %q; want the transcript's %q and the pane's %q",
			bySeat["native2"].CWD,
			bySeat["native3"].CWD,
			testjail.Place("/jail/work/lantern/.worktrees/demo"),
			testjail.Place("/jail/work/orchard"),
		)
	}
}

func TestHerdrLiveLossNoteIsNotBackendFailure(t *testing.T) {
	const note = "your last message was not answered — re-send it"
	output := Compose(
		Input{
			HerdrSeats: []gather.HerdrSeat{
				{
					Seat: fleetdb.Seat{
						SeatID:    "s1",
						SessionID: "sid1",
						Engine:    "cc",
						Backend:   "herdr",
						State:     "live",
						LostNote:  note,
					},
				},
			},
		},
	)
	if len(output.Rows) != 1 || output.Rows[0].LostNote != note || output.Rows[0].BackendError != "" ||
		output.Rows[0].Kind != LiveClaude {
		t.Fatalf("live recovery note=%+v", output.Rows)
	}
}

// A nonprimary-account native process also appears in gather's Agent list.
// The durable native address wins over that process-only representation.
func TestHerdrSeatsSuppressOnlyMatchingProcessAgents(t *testing.T) {
	for _, state := range []string{"live", "failed"} {
		t.Run(state, func(t *testing.T) {
			input := Input{
				Options: Options{View: AllView, PrimaryAccount: 1},
				ClaudeSeats: []ClaudeSeat{
					{Account: 1, ConfigDir: testjail.Place("/accounts/primary")},
					{Account: 2, ConfigDir: testjail.Place("/accounts/secondary")},
				},
				Transcripts: []store.Transcript{
					{UUID: "native", Path: testjail.Place("/jail/native.jsonl"), PromptCount: 3},
					{UUID: "agent", Path: testjail.Place("/jail/agent.jsonl")},
					{UUID: "tmux", Path: testjail.Place("/jail/tmux.jsonl")},
				},
				Snapshot: gather.Snapshot{
					Agents: []gather.Agent{
						{PID: 101, SessionID: "native", ConfigDir: testjail.Place("/accounts/secondary")},
						{PID: 102, SessionID: "agent", ConfigDir: testjail.Place("/accounts/secondary")},
					},
					Panes: []gather.ProbePane{{Socket: "cc-1-2-3", PaneID: "%0"}},
					Crumbs: []gather.Crumb{
						{
							Filename:       "cc-1-2-3.%0",
							TranscriptPath: testjail.Place("/jail/tmux.jsonl"),
							Socket:         "cc-1-2-3",
							PaneID:         "%0",
						},
					},
					ClaudeProcesses: []gather.ClaudeProcess{{Socket: "cc-1-2-3"}},
				},
				HerdrSeats: []gather.HerdrSeat{{Seat: fleetdb.Seat{
					SeatID:      "native-seat",
					SessionID:   "native",
					Engine:      string(pfmengine.Claude),
					Backend:     "herdr",
					State:       state,
					HerdrSocket: testjail.Place("/jail/herdr.sock"),
					HerdrPane:   "w6:p3",
				}}},
			}
			output := Compose(input)
			if len(output.Rows) != 4 { // One configured new-chat row and three existing chats.
				t.Fatalf("native process must have one addressed row, retaining genuine Agent/tmux: %+v", output.Rows)
			}
			byID := map[string]Row{}
			for _, row := range output.Rows {
				byID[row.ID] = row
			}
			native := byID["native"]
			if native.Backend != "herdr" || native.SeatID != "native-seat" || native.PaneID != "w6:p3" ||
				native.PromptCount != 3 ||
				byID["agent"].Kind != Agent ||
				byID["tmux"].Kind != LiveClaude ||
				byID["tmux"].Socket != "cc-1-2-3" {
				t.Fatalf("canonical native or genuine Agent/tmux lost: %+v", output.Rows)
			}
		})
	}
}

// A row's UserName is the part of its name a user chose: a Claude chat's
// custom title (its /rename), a Codex thread's indexed name, a native seat's
// name (launch --name, pfm chat name) when the engine carries none. A Claude
// /rename inside a named seat names its row; a chat named by its AI title or
// first prompt has none. Every row read from its indexed source says so.
func TestRowUserNameIsTheNameAUserChose(t *testing.T) {
	renamed := transcript("cc-renamed", "/claude/cc-renamed.jsonl", testjail.Place("/work"), "Mine", 100, 1, 1000)
	renamed.AITitle = "AI title"
	titled := transcript("cc-titled", "/claude/cc-titled.jsonl", testjail.Place("/work"), "", 100, 1, 1000)
	titled.AITitle, titled.FirstPrompt = "AI title", "first prompt"
	seated := transcript("cc-seated", "/claude/cc-seated.jsonl", testjail.Place("/work"), "Custom", 100, 1, 1000)
	named := transcript("cc-named", "/claude/cc-named.jsonl", testjail.Place("/work"), "", 100, 1, 1000)
	named.AITitle = "AI title"
	output := Compose(Input{
		Transcripts: []store.Transcript{renamed, titled, seated, named},
		HerdrSeats: []gather.HerdrSeat{
			{Seat: fleetdb.Seat{
				SeatID: "renamed-seat", SessionID: "cc-seated", Engine: "cc", Backend: "herdr", State: "live",
				Name: "Seat name", HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p3",
			}},
			{Seat: fleetdb.Seat{
				SeatID: "named-seat", SessionID: "cc-named", Engine: "cc", Backend: "herdr", State: "live",
				Name: "Seat name", HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p4",
			}},
		},
		Rollouts: []store.Rollout{
			userNameRollout("cx-named"),
			userNameRollout("cx-prompt"),
		},
		CxNames: map[string]string{"cx-named": "Codex Named"},
		Options: Options{View: AllView},
	})
	for _, test := range []struct{ id, name, user string }{
		{"cc-renamed", "Mine", "Mine"},
		{"cc-titled", "AI title", ""},
		{"cx-named", "Codex Named", "Codex Named"},
		{"cx-prompt", "fp", ""},
	} {
		row, found := rowByID(output.Rows, test.id)
		if !found || row.Name != test.name || row.UserName != test.user || !row.UserNameKnown {
			t.Fatalf(
				"row %s = %#v (found %v), want name %q and user name %q",
				test.id,
				row,
				found,
				test.name,
				test.user,
			)
		}
	}
	for _, test := range []struct{ seat, name string }{
		{"renamed-seat", "Custom"},
		{"named-seat", "Seat name"},
	} {
		native := slices.IndexFunc(output.Rows, func(row Row) bool { return row.SeatID == test.seat })
		if native < 0 {
			t.Fatalf("rows = %#v, want the native seat %s's row", output.Rows, test.seat)
		}
		if row := output.Rows[native]; row.Name != test.name || row.UserName != test.name || !row.UserNameKnown {
			t.Fatalf("native seat %s row name %q user name %q (known %v), want both %q",
				test.seat, row.Name, row.UserName, row.UserNameKnown, test.name)
		}
	}
}

// Codex's indexed names include engine-generated titles: unlike a Claude
// custom title, an indexed name cannot displace an explicit native seat name.
func TestHerdrCodexSeatNamesOverrideIndexedTitles(t *testing.T) {
	for _, tc := range []struct {
		name, seatName, indexedName, state, wantName, wantUser string
	}{
		{
			name: "live named seat", seatName: "PATHFINDER", indexedName: "Automatic engine title",
			state: "live", wantName: "PATHFINDER", wantUser: "PATHFINDER",
		},
		{
			name: "failed named seat", seatName: "PATHFINDER", indexedName: "Automatic engine title",
			state: "failed", wantName: "PATHFINDER", wantUser: "PATHFINDER",
		},
		{
			name: "seat name over first prompt", seatName: "PATHFINDER",
			state: "live", wantName: "PATHFINDER", wantUser: "PATHFINDER",
		},
		{
			name: "unnamed seat retains indexed title", indexedName: "Automatic engine title",
			state: "live", wantName: "Automatic engine title", wantUser: "Automatic engine title",
		},
		{
			name:  "unnamed seat retains first prompt",
			state: "live", wantName: "fp",
		},
		{
			name: "kill label stays authoritative", seatName: "_KILL_PATHFINDER", indexedName: "Automatic engine title",
			state: "live", wantName: "_KILL_PATHFINDER", wantUser: "_KILL_PATHFINDER",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rollout := userNameRollout("cx-native")
			output := Compose(Input{
				Options:  Options{View: AllView},
				Rollouts: []store.Rollout{rollout},
				CxNames:  map[string]string{rollout.ID: tc.indexedName},
				HerdrSeats: []gather.HerdrSeat{{Seat: fleetdb.Seat{
					SeatID: "native-seat", SessionID: rollout.ID, Engine: "cx", Backend: "herdr", State: tc.state,
					Name: tc.seatName, HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p3",
				}}},
			})
			if len(output.Rows) != 1 {
				t.Fatalf("native rows=%+v, want one addressed seat", output.Rows)
			}
			row := output.Rows[0]
			if row.Name != tc.wantName || row.UserName != tc.wantUser || !row.UserNameKnown ||
				row.SessionName != tc.seatName {
				t.Fatalf("native name=%q user=%q known=%v session=%q, want name=%q user=%q session=%q",
					row.Name, row.UserName, row.UserNameKnown, row.SessionName, tc.wantName, tc.wantUser, tc.seatName)
			}
			wantKind := LiveCodex
			if tc.state != "live" {
				wantKind = ResumeCodex
			}
			if row.Kind != wantKind || row.Path != rollout.Path || row.PromptCount != rollout.PromptCount ||
				row.SeatID != "native-seat" || row.PaneID != "w6:p3" {
				t.Fatalf("native seat or transcript metadata lost: %+v", row)
			}
		})
	}
}

func TestReservedSeatTitleNeverOverridesNativeSeatName(t *testing.T) {
	for _, native := range []bool{false, true} {
		input := Input{
			Options: Options{View: AllView},
			Transcripts: []store.Transcript{{
				UUID: "reserved-title", Path: testjail.Place("/jail/reserved.jsonl"), MTimeNS: 1000,
				CustomTitle: "SeAt:other", AITitle: "Automatic title",
			}},
		}
		wantName, wantUser := "Automatic title", ""
		if native {
			input.HerdrSeats = []gather.HerdrSeat{{Seat: fleetdb.Seat{
				SeatID: "native-seat", SessionID: "reserved-title", Engine: "cc", Backend: "herdr", State: "live",
				Name: "Chosen seat", HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p3",
			}}}
			wantName, wantUser = "Chosen seat", "Chosen seat"
		}
		output := Compose(input)
		if len(output.Rows) != 1 {
			t.Fatalf("native=%v rows=%+v", native, output.Rows)
		}
		row := output.Rows[0]
		if row.Name != wantName || row.UserName != wantUser || !row.UserNameKnown {
			t.Errorf("native=%v name=%q user=%q known=%v; want name=%q user=%q",
				native, row.Name, row.UserName, row.UserNameKnown, wantName, wantUser)
		}
	}
}

func userNameRollout(id string) store.Rollout {
	return store.Rollout{
		ID:          id,
		SessionID:   id,
		UserThread:  true,
		Path:        testjail.Place("/codex/sessions/rollout-") + id + ".jsonl",
		CWD:         testjail.Place("/work"),
		Size:        100,
		MTimeNS:     1000,
		FirstPrompt: "fp",
		PromptCount: 1,
	}
}

// A lost or failed seat lists only while its chat can resume: its transcript or rollout is indexed, as the
// chat's record names its project and directory, or its read failed and its absence is unproved. A seat with
// nothing to resume lists nowhere; a live seat lists with or without a record.
func TestHerdrDeadSeatListsOnlyWhileResumable(t *testing.T) {
	orchard := testjail.Place("/jail/work/orchard")
	input := Input{
		Options: Options{View: AllView},
		Transcripts: []store.Transcript{{
			UUID: "claude-kept", Path: testjail.Place("/jail/claude-kept.jsonl"), PromptCount: 2, CWD: orchard,
		}},
		Rollouts: []store.Rollout{{
			ID: "codex-kept", Path: testjail.Place("/jail/codex-kept.jsonl"), PromptCount: 4, CWD: orchard,
			UserThread: true,
		}},
	}
	for _, seat := range []struct {
		id, engine, state string
		unread            bool
	}{
		{"claude-kept", "cc", "lost", false},
		{"claude-gone", "cc", "lost", false},
		{"claude-failed", "cc", "failed", false},
		{"codex-kept", "cx", "failed", false},
		{"codex-gone", "cx", "lost", false},
		{"codex-unread", "cx", "lost", true},
		{"claude-live", "cc", "live", false},
	} {
		input.HerdrSeats = append(input.HerdrSeats, gather.HerdrSeat{
			Seat: fleetdb.Seat{
				SeatID: "seat-" + seat.id, SessionID: seat.id, Engine: seat.engine, Backend: "herdr",
				State: seat.state, HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w1:" + seat.id,
			},
			TranscriptUnread: seat.unread,
		})
	}
	type listed struct {
		Kind         Kind
		Project, CWD string
		PromptCount  int64
	}
	got := map[string]listed{}
	for _, row := range Compose(input).Rows {
		got[row.SeatID] = listed{row.Kind, row.Project, row.CWD, row.PromptCount}
	}
	want := map[string]listed{
		"seat-claude-kept":  {ResumeClaude, "orchard", orchard, 2},
		"seat-codex-kept":   {ResumeCodex, "orchard", orchard, 4},
		"seat-codex-unread": {ResumeCodex, "?", "", 0},
		"seat-claude-live":  {LiveClaude, "?", "", 0},
	}
	if len(got) != len(want) {
		t.Fatalf("listed seats = %+v, want %+v", got, want)
	}
	for id, row := range want {
		if got[id] != row {
			t.Errorf("seat %s listed %+v, want %+v", id, got[id], row)
		}
	}
}

// An agent with no pane and no transcript is no chat; a live chat with no name
// is listed under its last prompt, else as unnamed, with its folder.
func TestOnlyChatsAreListedAndNamelessOnesAreShown(t *testing.T) {
	output := Compose(Input{
		Options: Options{View: AllView, PrimaryAccount: 1},
		Transcripts: []store.Transcript{
			{UUID: "native", Path: testjail.Place("/jail/native.jsonl"), LastPrompt: "ship it"},
		},
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{{Socket: "cc-1-2-3", PaneID: "%0", CurrentPath: testjail.Place("/work/orbit")}},
			Agents: []gather.Agent{
				{PID: 101, SessionID: "ghost"},
				{PID: 102, SessionID: "paned", Socket: "cc-1-2-3", PaneID: "%0"},
			},
		},
		HerdrSeats: []gather.HerdrSeat{{Seat: fleetdb.Seat{
			SeatID: "seat", SessionID: "native", Engine: string(pfmengine.Claude), Backend: "herdr", State: "live",
			HerdrSocket: testjail.Place("/jail/herdr.sock"), HerdrPane: "w6:p3",
		}}},
	})
	if row, found := rowByID(output.Rows, "ghost"); found {
		t.Fatalf("listed an entry with no pane and no transcript: %#v", row)
	}
	if got := (&Row{Nameless: true, LastPrompt: "ship it"}).ShownName(); got != "ship it" {
		t.Fatalf("a nameless chat with a last prompt is shown as %q, want the prompt", got)
	}
	// A nameless chat's Name stays empty: a caller signs with it.
	if row, _ := rowByID(output.Rows, "paned"); row.Name != "" || row.ShownName() != "(unnamed)" {
		t.Fatalf("nameless row Name = %q shown %q, want none shown (unnamed)", row.Name, row.ShownName())
	}
	for id, want := range map[string][2]string{
		"paned":  {"(unnamed)", testjail.Place("/work/orbit")},
		"native": {"ship it", ""},
	} {
		row, found := rowByID(output.Rows, id)
		if !found || row.ListedName() != want[0] || row.CWD != want[1] {
			t.Fatalf(
				"%s row = %q in %q (listed %t), want %q in %q",
				id,
				row.ListedName(),
				row.CWD,
				found,
				want[0],
				want[1],
			)
		}
	}
}
