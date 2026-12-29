package picker

import (
	"bytes"
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

type gateAnswer struct {
	reboot bool
	asked  *[]action.GateRequest
}

func (gate gateAnswer) Confirm(_ context.Context, request action.GateRequest) (bool, error) {
	*gate.asked = append(*gate.asked, request)
	return gate.reboot, nil
}

func TestOpenPickedRowAsksCrosschat(t *testing.T) {
	ok := chatrouter.FakeAnswer{JSON: map[string]any{}}
	live := compose.Row{
		Kind: compose.LiveClaude, ID: liveID, Name: "w1", Socket: "cc-1", PaneID: "%0", Account: 1, C1H: true,
	}
	for _, test := range []struct {
		name   string
		row    compose.Row
		reboot bool
		key    bool // the reboot key, not Enter
		want   []string
		code   int
		stderr string
	}{
		{
			name: "a live chat attaches", row: live,
			want: []string{
				`status {"args":["` + liveID + `"],"json":true}`, `open {"args":["c1"],"json":true}`,
			},
		},
		{
			name: "the gate reboots it first", row: live, reboot: true,
			want: []string{
				`ls {"json":true}`,
				`reload {"bin":"{root}/seat-engine","chat":"c1","env":["CACHE_LIVE_CONTROL_MAIN_TTL=1h"],"home":"{root}/2"} +launch`,
				`status {"args":["` + liveID + `"],"json":true}`, `open {"args":["c1"],"json":true}`,
			},
		},
		{
			name: "the reboot key reloads now", row: live, key: true,
			want: []string{`ls {"json":true}`, `reload {"bin":"{root}/seat-engine","chat":"c1","env":["CACHE_LIVE_CONTROL_MAIN_TTL=1h"],"force":true,"home":"{root}/1"} +launch`},
		},
		{
			name: "a split row is not rebooted", row: compose.Row{Kind: compose.LiveSplit, Socket: "cc-1"}, key: true,
			code: 1, stderr: "a split live row cannot be rebooted as one chat",
		},
		{
			name: "a workbench chat whose folder is gone", code: 1, stderr: "workbench directory /gone is missing",
			row: compose.Row{Kind: compose.ResumeClaude, ID: liveID, Workbench: "w", CWD: "/gone"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var asked []action.GateRequest
			previousGate := openGate
			t.Cleanup(func() { openGate = previousGate })
			openGate = gateAnswer{reboot: test.reboot, asked: &asked}
			runtime, told := crosschatFake(t, map[string]chatrouter.FakeAnswer{
				"status": {JSON: map[string]any{
					"chat_id": "c1", "engine": "claude", "session_id": liveID, "state": "idle", "name": "w1",
				}},
				"ls":   {},
				"open": ok, "reload": ok,
			})
			row := test.row
			var stdout, stderr bytes.Buffer
			code := 0
			if test.key {
				if err := rebootRow(context.Background(), row, 1, true, &stderr, runtime); err != nil {
					code = 1
					stderr.WriteString(err.Error())
				}
			} else {
				code = openPickedRow(context.Background(), row, 2, true, "", &stdout, &stderr, &runtime)
			}
			want := test.want
			if want == nil {
				want = []string{}
			}
			if got := told(); code != test.code || !reflect.DeepEqual(got, want) ||
				!strings.Contains(stderr.String(), test.stderr) {
				t.Fatalf("code %d, told %q, stderr %q\nwant %d, %q, %q",
					code, got, stderr.String(), test.code, want, test.stderr)
			}
			if test.reboot {
				wantGate := []action.GateRequest{{
					Name: "w1", BirthAccount: 1, PrimaryAccount: 2, BirthCache1H: true, WantCache1H: true,
				}}
				if !reflect.DeepEqual(asked, wantGate) {
					t.Errorf("gate asked %+v, want %+v", asked, wantGate)
				}
			}
		})
	}
}

// A rebooted row that is no live seat opens under the account the person picked, not the engine's primary.
func TestOpenRebootedKeepsThePickedAccount(t *testing.T) {
	original := openRow
	t.Cleanup(func() { openRow = original })
	account := -1
	openRow = func(
		_ context.Context, _ compose.Row, primary int, _ bool, _ string, _, _ io.Writer, _ *pfmconfig.Runtime,
	) int {
		account = primary
		return 0
	}
	outcome := ui.Outcome{Kind: ui.OutcomeReboot, Row: compose.Row{Kind: compose.ResumeClaude}, PrimaryAccount: 2}
	var stdout, stderr bytes.Buffer
	code := openRebooted(context.Background(), outcome, true, paths.Values{}, &stdout, &stderr, &pfmconfig.Runtime{})
	if code != 0 || account != 2 {
		t.Fatalf("openRebooted = %d under account %d; want 0 under account 2", code, account)
	}
}
