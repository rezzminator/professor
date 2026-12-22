package compose

import (
	"errors"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/store"
)

// nativeSeat is a Herdr seat of the named chat at one pane of the jail's Herdr socket.
func nativeSeat(id, session, engine, state, paneID, name string) gather.HerdrSeat {
	return gather.HerdrSeat{Seat: fleetdb.Seat{
		SeatID: id, SessionID: session, Engine: engine, Backend: "herdr", State: state, Name: name,
		HerdrSocket: placed("/jail/herdr.sock"), HerdrPane: paneID,
	}}
}

// tmuxClaude is the snapshot of one live tmux Claude running the transcript at path.
func tmuxClaude(path string) gather.Snapshot {
	return gather.Snapshot{
		Panes:           []gather.ProbePane{pane("cc-1-2-3", "%0")},
		Crumbs:          []gather.Crumb{crumb("cc-1-2-3", "%0", path)},
		ClaudeProcesses: []gather.ClaudeProcess{{Socket: "cc-1-2-3"}},
	}
}

func userNameRollout(id string) store.Rollout {
	result := rollout("/codex/sessions/rollout-"+id+".jsonl", id, "/work", "fp", 100, 1000, 1)
	result.SessionID = id
	return result
}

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
				Transcripts: []store.Transcript{{
					UUID: "sid1", Path: placed("/jail/session.jsonl"), CustomTitle: "INDEX", IsBG: tc.bg,
					PromptCount: tc.prompts,
				}},
				HerdrSeats: []gather.HerdrSeat{nativeSeat("seat1", "sid1", "cc", "live", "w6:p3", tc.label)},
			}
			if tc.kill {
				input.Killed = []store.Killed{{ID: "sid1", Engine: "cc", BaselinePrompts: tc.baseline}}
			}
			output := Compose(input)
			if len(output.Rows) != tc.wantRows {
				t.Fatalf("native rows=%+v, want %d", output.Rows, tc.wantRows)
			}
			for _, row := range output.Rows {
				if row.SeatID != "seat1" || row.Path != input.Transcripts[0].Path || row.Killed != tc.wantKilled ||
					row.BG != tc.bg {
					t.Fatalf("canonical native metadata=%+v", row)
				}
			}
		})
	}
}

func TestHerdrSeatsKeepDistinctAddressesAndTranscriptMetadata(t *testing.T) {
	shared := placed("/jail/shared.jsonl")
	unread := nativeSeat("native1", "shared", "cc", "live", "w6:p3", "")
	unread.Err = errors.New("HERDR UNREACHABLE first socket")
	// The pane's directory is its supervisor's, opened in the home directory.
	recorded := nativeSeat("native2", "shared", "cc", "live", "w6:p4", "")
	recorded.CWD = placed("/jail")
	unrecorded := nativeSeat("native3", "unrecorded", "cc", "live", "w6:p5", "")
	unrecorded.CWD = placed("/jail/work/orchard")
	work := placed("/jail/work/lantern/.worktrees/demo")
	output := Compose(Input{
		Options:     Options{View: AllView},
		Transcripts: []store.Transcript{{UUID: "shared", Path: shared, PromptCount: 3, Size: 42, CWD: work}},
		Snapshot:    tmuxClaude(shared),
		HerdrSeats:  []gather.HerdrSeat{unread, recorded, unrecorded},
	})
	if len(output.Rows) != 4 {
		t.Fatalf("rows=%+v; want original tmux seat and three native seats", output.Rows)
	}
	bySeat := map[string]Row{}
	for _, row := range output.Rows {
		bySeat[row.SeatID] = row
		if row.SeatID != "native3" &&
			(row.ID != "shared" || row.Path != shared || row.PromptCount != 3 || row.Size != 42) {
			t.Fatalf("session metadata lost: %+v", row)
		}
	}
	if bySeat[""].Socket != "cc-1-2-3" || bySeat["native1"].PaneID != "w6:p3" || bySeat["native2"].PaneID != "w6:p4" ||
		bySeat["native1"].BackendError == "" || bySeat["native2"].BackendError != "" {
		t.Fatalf("seat address or error lost: %+v", bySeat)
	}
	// The chat's own record names where it runs; a chat with none takes its pane's.
	want(t, "row directories", []string{bySeat["native2"].CWD, bySeat["native3"].CWD},
		[]string{work, placed("/jail/work/orchard")})
}

func TestHerdrLiveLossNoteIsNotBackendFailure(t *testing.T) {
	const note = "your last message was not answered — re-send it"
	lost := nativeSeat("s1", "sid1", "cc", "live", "", "")
	lost.Seat.LostNote = note
	output := Compose(Input{HerdrSeats: []gather.HerdrSeat{lost}})
	if len(output.Rows) != 1 || output.Rows[0].LostNote != note || output.Rows[0].BackendError != "" ||
		output.Rows[0].Kind != LiveClaude {
		t.Fatalf("live recovery note=%+v", output.Rows)
	}
}

// A nonprimary-account native process also appears in gather's Agent list: the durable native address wins
// over that process-only representation.
func TestHerdrSeatsSuppressOnlyMatchingProcessAgents(t *testing.T) {
	for _, state := range []string{"live", "failed"} {
		t.Run(state, func(t *testing.T) {
			snapshot := tmuxClaude(placed("/jail/tmux.jsonl"))
			snapshot.Agents = []gather.Agent{
				{PID: 101, SessionID: "native", ConfigDir: placed("/accounts/secondary")},
				{PID: 102, SessionID: "agent", ConfigDir: placed("/accounts/secondary")},
			}
			output := Compose(Input{
				Options: Options{View: AllView, PrimaryAccount: 1},
				ClaudeSeats: []ClaudeSeat{
					{Account: 1, ConfigDir: placed("/accounts/primary")},
					{Account: 2, ConfigDir: placed("/accounts/secondary")},
				},
				Transcripts: []store.Transcript{
					{UUID: "native", Path: placed("/jail/native.jsonl"), PromptCount: 3},
					{UUID: "agent", Path: placed("/jail/agent.jsonl")},
					{UUID: "tmux", Path: placed("/jail/tmux.jsonl")},
				},
				Snapshot: snapshot,
				HerdrSeats: []gather.HerdrSeat{
					nativeSeat("native-seat", "native", string(pfmengine.Claude), state, "w6:p3", ""),
				},
			})
			if len(output.Rows) != 4 { // One configured new-chat row and three existing chats.
				t.Fatalf("native process must have one addressed row beside Agent and tmux: %+v", output.Rows)
			}
			native := mustRow(t, output.Rows, "native")
			agent, tmux := mustRow(t, output.Rows, "agent"), mustRow(t, output.Rows, "tmux")
			if native.Backend != "herdr" || native.SeatID != "native-seat" || native.PaneID != "w6:p3" ||
				native.PromptCount != 3 || agent.Kind != Agent || tmux.Kind != LiveClaude || tmux.Socket != "cc-1-2-3" {
				t.Fatalf("canonical native or genuine Agent/tmux lost: %+v", output.Rows)
			}
		})
	}
}

// seatRow is the one row of the seat.
func seatRow(t *testing.T, rows []Row, seatID string) Row {
	t.Helper()
	return onlyRow(t, rows, func(row Row) bool { return row.SeatID == seatID })
}

// A row's UserName is the part of its name a user chose: a Claude chat's custom title (its /rename), a
// Codex thread's indexed name, a native seat's name when the engine carries none. Every row read from its
// indexed source says so.
func TestRowUserNameIsTheNameAUserChose(t *testing.T) {
	chat := func(id, custom string) store.Transcript {
		return transcript(id, "/claude/"+id+".jsonl", placed("/work"), custom, 100, 1, 1000)
	}
	renamed, titled := chat("cc-renamed", "Mine"), chat("cc-titled", "")
	seated, named := chat("cc-seated", "Custom"), chat("cc-named", "")
	renamed.AITitle, titled.AITitle, named.AITitle = "AI title", "AI title", "AI title"
	titled.FirstPrompt = "first prompt"
	output := Compose(Input{
		Transcripts: []store.Transcript{renamed, titled, seated, named},
		HerdrSeats: []gather.HerdrSeat{
			nativeSeat("renamed-seat", "cc-seated", "cc", "live", "w6:p3", "Seat name"),
			nativeSeat("named-seat", "cc-named", "cc", "live", "w6:p4", "Seat name"),
		},
		Rollouts: []store.Rollout{userNameRollout("cx-named"), userNameRollout("cx-prompt")},
		CxNames:  map[string]string{"cx-named": "Codex Named"},
		Options:  Options{View: AllView},
	})
	type names struct {
		Name, User string
		Known      bool
	}
	of := func(row Row) names { return names{row.Name, row.UserName, row.UserNameKnown} }
	for id, expected := range map[string]names{
		"cc-renamed": {"Mine", "Mine", true},
		"cc-titled":  {"AI title", "", true},
		"cx-named":   {"Codex Named", "Codex Named", true},
		"cx-prompt":  {"fp", "", true},
	} {
		want(t, id, of(mustRow(t, output.Rows, id)), expected)
	}
	for seat, name := range map[string]string{"renamed-seat": "Custom", "named-seat": "Seat name"} {
		want(t, seat, of(seatRow(t, output.Rows, seat)), names{name, name, true})
	}
}

// Codex's indexed names include engine-generated titles: unlike a Claude custom title, an indexed name
// cannot displace an explicit native seat name.
func TestHerdrCodexSeatNamesOverrideIndexedTitles(t *testing.T) {
	for _, tc := range []struct {
		name, seatName, indexedName, state, wantName, wantUser string
	}{
		{"live named seat", "PATHFINDER", "Automatic engine title", "live", "PATHFINDER", "PATHFINDER"},
		{"failed named seat", "PATHFINDER", "Automatic engine title", "failed", "PATHFINDER", "PATHFINDER"},
		{"seat name over first prompt", "PATHFINDER", "", "live", "PATHFINDER", "PATHFINDER"},
		{
			"unnamed seat retains indexed title", "", "Automatic engine title", "live",
			"Automatic engine title", "Automatic engine title",
		},
		{"unnamed seat retains first prompt", "", "", "live", "fp", ""},
		{
			"kill label stays authoritative", "_KILL_PATHFINDER", "Automatic engine title", "live",
			"_KILL_PATHFINDER", "_KILL_PATHFINDER",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := userNameRollout("cx-native")
			output := Compose(Input{
				Options:  Options{View: AllView},
				Rollouts: []store.Rollout{chat},
				CxNames:  map[string]string{chat.ID: tc.indexedName},
				HerdrSeats: []gather.HerdrSeat{
					nativeSeat("native-seat", chat.ID, "cx", tc.state, "w6:p3", tc.seatName),
				},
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
			if row.Kind != wantKind || row.Path != chat.Path || row.PromptCount != chat.PromptCount ||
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
				UUID: "reserved-title", Path: placed("/jail/reserved.jsonl"), MTimeNS: 1000,
				CustomTitle: "SeAt:other", AITitle: "Automatic title",
			}},
		}
		wantName, wantUser := "Automatic title", ""
		if native {
			input.HerdrSeats = []gather.HerdrSeat{
				nativeSeat("native-seat", "reserved-title", "cc", "live", "w6:p3", "Chosen seat"),
			}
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

// A lost or failed seat lists only while its chat can resume: its transcript or rollout is indexed, as the
// chat's record names its project and directory, or its read failed and its absence is unproved. A seat with
// nothing to resume lists nowhere; a live seat lists with or without a record.
func TestHerdrDeadSeatListsOnlyWhileResumable(t *testing.T) {
	orchard := placed("/jail/work/orchard")
	input := Input{
		Options: Options{View: AllView},
		Transcripts: []store.Transcript{{
			UUID: "claude-kept", Path: placed("/jail/claude-kept.jsonl"), PromptCount: 2, CWD: orchard,
		}},
		Rollouts: []store.Rollout{{
			ID: "codex-kept", Path: placed("/jail/codex-kept.jsonl"), PromptCount: 4, CWD: orchard,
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
		dead := nativeSeat("seat-"+seat.id, seat.id, seat.engine, seat.state, "w1:"+seat.id, "")
		dead.TranscriptUnread = seat.unread
		input.HerdrSeats = append(input.HerdrSeats, dead)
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
	expected := map[string]listed{
		"seat-claude-kept":  {ResumeClaude, "orchard", orchard, 2},
		"seat-codex-kept":   {ResumeCodex, "orchard", orchard, 4},
		"seat-codex-unread": {ResumeCodex, "?", "", 0},
		"seat-claude-live":  {LiveClaude, "?", "", 0},
	}
	want(t, "listed seats", got, expected)
}

// A chat reloaded into a new seat leaves the old one behind: only one of them is the chat.
func TestHerdrSeatsLeftBehindByOneChatListItOnce(t *testing.T) {
	input := Input{Options: Options{View: AllView}}
	for _, session := range []string{"ended", "moved", "even"} {
		input.Transcripts = append(input.Transcripts, store.Transcript{
			UUID:        session,
			Path:        placed("/jail/" + session + ".jsonl"),
			PromptCount: 2,
			CWD:         placed("/jail/work/orchard"),
		})
	}
	for _, seat := range []struct {
		id, session, state string
		updated            int64
	}{
		{"ended-new", "ended", "lost", 9},
		{"ended-old", "ended", "lost", 5},
		{"moved-gone", "moved", "lost", 9},
		{"moved-here", "moved", "live", 5},
		{"even-a", "even", "failed", 5},
		{"even-b", "even", "lost", 5},
		{"unread-old", "unread", "lost", 5},
		{"unread-new", "unread", "failed", 9},
	} {
		native := nativeSeat(seat.id, seat.session, "cc", seat.state, "w1:"+seat.id, "")
		native.Seat.UpdatedAt = seat.updated
		// The old seat of "unread" may still be resumed; its newer one, with no transcript, may not.
		native.TranscriptUnread = seat.id == "unread-old"
		input.HerdrSeats = append(input.HerdrSeats, native)
	}
	got := map[string]Kind{}
	for _, row := range Compose(input).Rows {
		got[row.SeatID] = row.Kind
	}
	want(t, "listed seats", got,
		map[string]Kind{
			"ended-new": ResumeClaude, "moved-here": LiveClaude, "even-b": ResumeClaude, "unread-old": ResumeClaude,
		})
}

// An agent with no pane and no transcript is no chat; a live chat with no name
// is listed under a prompt, else as unnamed, with its folder; a program reads
// only a title or a seat's name as its name, never the prompt.
func TestOnlyChatsAreListedAndNamelessOnesAreShown(t *testing.T) {
	liveSeat := func(session, name string, engine pfmengine.ID) gather.HerdrSeat {
		return gather.HerdrSeat{Seat: fleetdb.Seat{
			SeatID: "seat-" + session, SessionID: session, Name: name, Engine: string(engine), Backend: "herdr",
			State: "live", HerdrSocket: placed("/jail/herdr.sock"), HerdrPane: "w6:p3",
		}}
	}
	output := Compose(Input{
		Options: Options{View: AllView, PrimaryAccount: 1},
		Transcripts: []store.Transcript{
			{UUID: "native", Path: placed("/jail/native.jsonl"), LastPrompt: "ship it"},
			{UUID: "prompted", Path: placed("/jail/prompted.jsonl"), FirstPrompt: "fix the build"},
			{UUID: "titled", Path: placed("/jail/titled.jsonl"), AITitle: "Build fix", FirstPrompt: "fix the build"},
			{UUID: "called", Path: placed("/jail/called.jsonl"), FirstPrompt: "fix the build"},
		},
		Rollouts: []store.Rollout{
			{ID: "thread", Path: placed("/jail/thread.jsonl"), FirstPrompt: "fix the thread"},
		},
		Snapshot: gather.Snapshot{
			Panes: []gather.ProbePane{{Socket: "cc-1-2-3", PaneID: "%0", CurrentPath: placed("/work/orbit")}},
			Agents: []gather.Agent{
				{PID: 101, SessionID: "ghost"},
				{PID: 102, SessionID: "paned", Socket: "cc-1-2-3", PaneID: "%0"},
			},
		},
		HerdrSeats: []gather.HerdrSeat{
			liveSeat("native", "", pfmengine.Claude), liveSeat("prompted", "", pfmengine.Claude),
			liveSeat("titled", "", pfmengine.Claude), liveSeat("called", "BUILDER", pfmengine.Claude),
			liveSeat("thread", "", pfmengine.Codex),
		},
	})
	mustNotRow(t, output.Rows, "ghost")
	if got := (&Row{Nameless: true, LastPrompt: "ship it"}).ShownName(); got != "ship it" {
		t.Fatalf("a nameless chat with a last prompt is shown as %q, want the prompt", got)
	}
	// A nameless chat's Name stays empty: a caller signs with it.
	if row, _ := rowByID(output.Rows, "paned"); row.Name != "" || row.ShownName() != "(unnamed)" {
		t.Fatalf("nameless row Name = %q shown %q, want none shown (unnamed)", row.Name, row.ShownName())
	}
	for id, want := range map[string][3]string{
		"paned":    {"(unnamed)", placed("/work/orbit"), ""},
		"native":   {"ship it", "", ""},
		"prompted": {"fix the build", "", ""},
		"titled":   {"Build fix", "", "Build fix"},
		"called":   {"BUILDER", "", "BUILDER"},
		"thread":   {"fix the thread", "", ""},
	} {
		row, found := rowByID(output.Rows, id)
		if got := [3]string{row.ListedName(), row.CWD, row.GivenName()}; !found || got != want {
			t.Fatalf("%s row (listed name, folder, given name) = %q (listed %t), want %q", id, got, found, want)
		}
	}
}
