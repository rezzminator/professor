package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// TestListNeverListsThePickerPlaceholders pins which rows ls drops: only
// the picker's "start a new chat" actions, which have no chat behind them. A
// Booting row is a real chat with a live pane — it answers call by name — so
// it is listed, never reported absent for its first minute.
func TestListNeverListsThePickerPlaceholders(t *testing.T) {
	for _, kind := range []compose.Kind{compose.NewClaude, compose.NewCodex, compose.NewOpenCode} {
		if !placeholderRow(kind) {
			t.Errorf("placeholder kind %s would be listed", kind)
		}
	}
	for _, kind := range []compose.Kind{
		compose.Booting, compose.LiveClaude, compose.LiveCodex, compose.LiveSplit, compose.Agent,
		compose.ResumeClaude, compose.ResumeCodex, compose.ResumeOpenCode,
	} {
		if placeholderRow(kind) {
			t.Errorf("real row kind %s would be dropped", kind)
		}
	}
}

// TestSelectLiveOnlyDropsKilledAndResumableRows pins the CLI's live listing:
// a killed live chat (by tombstone or by name) is counted, never listed, and a
// resumable row is neither.
func TestSelectLiveOnlyDropsKilledAndResumableRows(t *testing.T) {
	rows := []compose.Row{
		{Kind: compose.LiveClaude, ID: "live", CWD: "/work/alpha"},
		{Kind: compose.LiveClaude, ID: "killed", CWD: "/work/alpha", Killed: true},
		{Kind: compose.LiveCodex, ID: "name-killed", CWD: "/work/alpha", NameKilled: true},
		{Kind: compose.ResumeClaude, ID: "resumable", CWD: "/work/alpha"},
	}
	result := Select(rows, 9, ListRequest{LiveOnly: true})
	if len(result.Rows) != 1 || result.Rows[0].ID != "live" || result.KilledCount != 2 {
		t.Fatalf("live-only select = %+v, want only the live row and 2 killed", result)
	}
	if every := Select(rows, 9, ListRequest{}); len(every.Rows) != 4 || every.KilledCount != 9 {
		t.Fatalf(
			"unfiltered select = %d rows killed %d, want 4 rows and the scan's tally",
			len(every.Rows),
			every.KilledCount,
		)
	}
}

func TestSelectLiveOnlyKeepsNativeDiagnosticsNonAddressable(t *testing.T) {
	for _, tc := range []struct {
		name, backend, diagnostic string
		killed                    bool
		want                      int
	}{
		{"failed", "herdr", "HERDR FAILED: engine exited", false, 1},
		{"lost", "herdr", "HERDR LOST: engine exited", false, 1},
		{"killed diagnostic", "herdr", "HERDR FAILED: engine exited", true, 0},
		{"ordinary resume", "herdr", "", false, 0},
		{"tmux resume", "", "warning", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := compose.Row{
				Kind:         compose.ResumeClaude,
				ID:           "diagnostic",
				SeatID:       "failed",
				Backend:      tc.backend,
				BackendError: tc.diagnostic,
				Killed:       tc.killed,
				CWD:          "/work/alpha",
			}
			result := Select([]compose.Row{row}, 0, ListRequest{LiveOnly: true})
			if len(result.Rows) != tc.want {
				t.Fatalf("native diagnostics=%+v, want %d visible rows", result.Rows, tc.want)
			}
			if tc.want == 1 {
				if result.Rows[0].Kind.IsAddressable() || result.Rows[0].BackendError != tc.diagnostic ||
					result.Rows[0].Kind != compose.ResumeClaude {
					t.Fatalf("diagnostic became live or lost cause: %+v", result.Rows[0])
				}
			}
		})
	}
}

// TestRowsPresenceAddressesEachRowsTmuxServerAndNamesItsFailure pins the
// row-to-seat mapping: a row with a socket is read through its tmux session on
// the socket under the tmux directory, a resumable row (no socket) is in no
// Herdr, and an unaddressable socket is that row's herdr error.
func TestRowsPresenceAddressesEachRowsTmuxServerAndNamesItsFailure(t *testing.T) {
	tmuxDir := t.TempDir()
	values := paths.Values{TmuxDir: tmuxDir}
	stored, err := json.Marshal(herdr.Stored{
		Clients: map[string]herdr.Client{"1": {Pane: "w6:p2", Terminal: "term_a", Socket: "/no/such/herdr.sock"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := []compose.Row{
		{Kind: compose.LiveClaude, Name: "registered", Socket: "cc-1", SessionName: "sess-1", PaneID: "%1"},
		{Kind: compose.ResumeClaude, Name: "resumable"},
		{Kind: compose.LiveClaude, Name: "escaping", Socket: "../cc-2", SessionName: "sess-2"},
		{Kind: compose.LiveClaude, Name: "unset", Socket: "cc-3", SessionName: "sess-3"},
		// Its tmux server ended between the scan and this read; the other's refuses the read.
		{Kind: compose.LiveClaude, Name: "ended", Socket: "cc-4", SessionName: "sess-4"},
		{Kind: compose.LiveClaude, Name: "refused", Socket: "cc-5", SessionName: "sess-5"},
	}
	refusal := errors.New("tmux show-options -qv -t sess-5 @pfm_herdr: exit status 1: " +
		"error connecting to " + filepath.Join(tmuxDir, "cc-5") + " (Permission denied)")
	var ran []string
	var recording sync.Mutex // the rows are read at once
	var warn strings.Builder
	probe := herdr.Probe{
		Getenv:   func(string) string { return "/bin/herdr" },
		LookPath: func(string) (string, error) { return "", errors.New("unused") },
		Tmux: func(_ context.Context, socketPath string, args ...string) (string, error) {
			recording.Lock()
			ran = append(ran, socketPath+" "+strings.Join(args, " "))
			recording.Unlock()
			switch filepath.Base(socketPath) + " " + args[0] {
			case "cc-1 show-options":
				return string(stored), nil
			case "cc-4 show-options":
				return "", fmt.Errorf(
					"tmux show-options -qv -t sess-4 @pfm_herdr: %w: %s",
					gather.ErrServerGone,
					socketPath,
				)
			case "cc-5 show-options":
				return "", refusal
			}
			return "", nil
		},
		Call: func(_ context.Context, socket string, _ ...[]byte) ([]json.RawMessage, error) {
			return nil, errors.New("dial " + socket + ": refused")
		},
		ServerGone: realHerdrProbe(nil, values, "").ServerGone,
		Warn:       &warn,
	}
	got := rowsPresence(context.Background(), probe, values, rows)
	if len(got) != len(rows) {
		t.Fatalf("rowsPresence = %q, want one entry per row", got)
	}
	if !strings.HasPrefix(got[0], "herdr unreachable: ") || !strings.Contains(got[0], "refused") {
		t.Errorf("registered row with an unreachable Herdr = %q, want herdr unreachable naming the refusal", got[0])
	}
	if got[1] != herdr.PresenceNotInHerdr {
		t.Errorf("resumable row = %q, want %q", got[1], herdr.PresenceNotInHerdr)
	}
	if !strings.HasPrefix(got[2], "herdr error: ") || !strings.Contains(got[2], "escaping") {
		t.Errorf("row with an unaddressable socket = %q, want herdr error naming the row", got[2])
	}
	if got[3] != herdr.PresenceNotInHerdr {
		t.Errorf("row whose session holds no %s = %q, want %q", herdr.StoredOption, got[3], herdr.PresenceNotInHerdr)
	}
	if got[4] != herdr.PresenceNotInHerdr {
		t.Errorf("row whose tmux server ended during the listing = %q, want %q", got[4], herdr.PresenceNotInHerdr)
	}
	if want := "herdr error: read @pfm_herdr of sess-5: " + refusal.Error(); got[5] != want {
		t.Errorf("row whose tmux read was refused = %q, want %q", got[5], want)
	}
	refusedWarning := fmt.Sprintf("pfm chat ls: herdr presence of {SocketPath:%s Session:sess-5 Pane: Name:refused "+
		"PanePIDs:[] Err:<nil>}: read @pfm_herdr of sess-5: %v\n", filepath.Join(tmuxDir, "cc-5"), refusal)
	if !strings.Contains(warn.String(), refusedWarning) || strings.Contains(warn.String(), "Name:ended") {
		t.Errorf("warnings = %q, want %q and no line for the ended chat", warn.String(), refusedWarning)
	}
	wantRan := []string{
		filepath.Join(tmuxDir, "cc-1") + " show-options -qv -t sess-1 @pfm_herdr",
		filepath.Join(tmuxDir, "cc-1") + " list-clients -t sess-1 -F #{client_pid}",
		filepath.Join(tmuxDir, "cc-3") + " show-options -qv -t sess-3 @pfm_herdr",
		filepath.Join(tmuxDir, "cc-3") + " list-clients -t sess-3 -F #{client_pid}",
		filepath.Join(tmuxDir, "cc-4") + " show-options -qv -t sess-4 @pfm_herdr",
		filepath.Join(tmuxDir, "cc-5") + " show-options -qv -t sess-5 @pfm_herdr",
	}
	slices.Sort(ran)
	slices.Sort(wantRan)
	if strings.Join(ran, "|") != strings.Join(wantRan, "|") {
		t.Errorf("tmux commands = %q, want %q", ran, wantRan)
	}
}

// TestPresenceOfNeverReadsAnUnreadRowAsAbsence pins the accessor both surfaces
// share: a row whose presence was not read says so, never an empty string.
func TestPresenceOfNeverReadsAnUnreadRowAsAbsence(t *testing.T) {
	result := ListResult{Herdr: []string{"w6:p2 .professor idle pfm-1"}}
	if got := result.PresenceOf(0); got != "w6:p2 .professor idle pfm-1" {
		t.Errorf("PresenceOf(0) = %q, want the row's own presence", got)
	}
	for _, index := range []int{-1, 1} {
		if got := result.PresenceOf(index); !strings.HasPrefix(got, "herdr error: ") {
			t.Errorf("PresenceOf(%d) = %q, want a herdr error for a row never read", index, got)
		}
	}
}

// argvProc is a process table of fixed argv per pid.
type argvProc struct {
	gather.ProcFS
	argv map[int][]string
}

func (proc argvProc) Cmdline(pid int) ([]string, error) {
	argv, found := proc.argv[pid]
	if !found {
		return nil, errors.New("no such process")
	}
	return argv, nil
}

// TestHooklessLaunchReadsTheEnginesSettingsAsTheSpawnAuditDoes pins the
// presence layer's "launched without Herdr hooks" read: known only when the
// pane's Claude argv carries a --settings payload (or none and is not a resume),
// unknown — never guessed — when the launch cannot be read.
func TestHooklessLaunchReadsTheEnginesSettingsAsTheSpawnAuditDoes(t *testing.T) {
	herdrHook := func(event herdr.Event) string {
		return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":` +
			jsonQuote(herdr.HookCommand("/h/.local/bin/pfm", pfmengine.Claude, event)) + `}]}]}}`
	}
	const usageOnly = `{"hooks":{"UserPromptSubmit":[{"hooks":[{"type":"command",` +
		`"command":"/h/.local/bin/pfm usage-hook"}]}]}}`
	cases := []struct {
		name         string
		pids         []int
		argv         map[int][]string
		wantHookless bool
		wantKnown    bool
		wantWarn     string
	}{
		{
			name: "payload without a Herdr hook", pids: []int{10},
			argv:         map[int][]string{10: {"/opt/claude", "--settings", usageOnly}},
			wantHookless: true, wantKnown: true,
		},
		{
			name: "payload with the Herdr hooks", pids: []int{10},
			argv:      map[int][]string{10: {"/opt/claude", "--settings", herdrHook(herdr.EventIdle)}},
			wantKnown: true,
		},
		{
			name: "file-backed settings are unverified", pids: []int{10},
			argv: map[int][]string{10: {"/opt/claude", "--settings", "/etc/settings.json"}},
		},
		{
			name: "resumed argv with no payload is unverified", pids: []int{10},
			argv: map[int][]string{10: {"/opt/claude", "--resume", "abc"}},
		},
		{
			name: "no Claude process in the pane", pids: []int{10},
			argv: map[int][]string{10: {"/bin/zsh"}},
		},
		{name: "no pane process", pids: nil},
		{
			name: "an unreadable pane process is warned and skipped", pids: []int{9, 10},
			argv:         map[int][]string{10: {"/opt/claude", "--settings", usageOnly}},
			wantHookless: true, wantKnown: true, wantWarn: "pid 9: no such process",
		},
		{
			name: "an unparsable payload is unverified and warned", pids: []int{10},
			argv: map[int][]string{10: {"/opt/claude", "--settings", "{not json"}},
			wantWarn: "pfm chat ls: herdr hookless read of seat w1: parse launch of pid 10: --settings: " +
				"invalid character 'n' looking for beginning of object key string; left to Claude as written\n",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var warn bytes.Buffer
			read := hooklessLaunch(&warn, argvProc{argv: test.argv}, "/opt/claude")
			hookless, known := read(herdr.Seat{Name: "w1", PanePIDs: test.pids})
			if hookless != test.wantHookless || known != test.wantKnown {
				t.Fatalf(
					"hooklessLaunch = hookless %v known %v, want %v %v",
					hookless, known, test.wantHookless, test.wantKnown,
				)
			}
			if test.wantWarn == "" && warn.Len() != 0 {
				t.Fatalf("hooklessLaunch warned %q on a readable launch", warn.String())
			}
			if test.wantWarn != "" &&
				(!strings.Contains(warn.String(), test.wantWarn) || !strings.Contains(warn.String(), "w1")) {
				t.Fatalf("hooklessLaunch warn = %q, want the seat and %q", warn.String(), test.wantWarn)
			}
		})
	}
}

func jsonQuote(text string) string {
	encoded, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
