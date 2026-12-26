package chatrouter

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
)

// A running Claude chat with no terminal opens through the agent opener when Claude's own record says a background
// agent runs it, by every verb that opens; any other chat there keeps crosschat's refusal.
func TestOpenSendsABackgroundAgentToTheAgentOpener(t *testing.T) {
	const (
		look    = `status {"args":["w1"],"json":true}`
		refusal = "open: chat c1 runs in a terminal crosschat does not know: no terminal"
	)
	refused := []FakeAnswer{{Exit: 9, Text: "crosschat: " + refusal, Failed: true}}
	person := func(verbs Verbs) (Opened, error) { return verbs.Open(context.Background(), "picker", "w1") }
	for _, test := range []struct {
		name    string
		run     func(Verbs) (Opened, error)
		kind    string // of the process record, "" for none
		row     map[string]any
		answers []FakeAnswer
		asked   []string
		want    Opened
		account int // the agent opener is asked for the agent on this account, 0 for never asked
		cache1H bool
		wantErr string
	}{
		{
			name: "a background agent", run: person, kind: "bg", asked: []string{look},
			want: Opened{Name: "w1", Agent: true, line: "agent line", Warnings: []string{"moved"}}, account: 1, cache1H: true,
		},
		{
			name: "on the account and cache picked", kind: "bg", asked: []string{look},
			run: func(verbs Verbs) (Opened, error) {
				return verbs.OpenUnder(context.Background(), "picker", "w1", Under{Account: 2, Cache1H: new(bool)})
			},
			want: Opened{Name: "w1", Agent: true, line: "agent line", Warnings: []string{"moved"}}, account: 2,
		},
		{
			name: "for an agent, shown to nobody", kind: "bg", asked: []string{look},
			run:  func(verbs Verbs) (Opened, error) { return verbs.Open(context.Background(), DoorMCPOpen, "w1") },
			want: Opened{Name: "w1", Agent: true},
		},
		{
			name: "switched to from a chat that keeps its terminal", kind: "bg", asked: []string{look},
			run:  func(verbs Verbs) (Opened, error) { return verbs.Switch(context.Background(), "w1") },
			want: Opened{Name: "w1", Agent: true},
		},
		{
			name: "an interactive chat in no known terminal", run: person, kind: "interactive", answers: refused,
			asked: []string{look, `open {"args":["c1"],"json":true}`}, wantErr: refusal,
		},
		{
			name: "a chat with no record", run: person, answers: refused,
			asked: []string{look, `open {"args":["c1"],"json":true}`}, wantErr: refusal,
		},
		{
			name: "a job whose chat still has its pane", run: person, kind: "bg",
			row: map[string]any{"terminal": "tmux:/run/cc-9:%0"}, answers: refused,
			asked: []string{look, `open {"args":["c1"],"json":true}`}, wantErr: refusal,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t)
			home := filepath.Join(rig.verbs.Runtime.Paths.Home, ".cc", "2")
			if test.kind != "" {
				sessions := filepath.Join(home, "sessions")
				if err := os.MkdirAll(sessions, 0o700); err != nil {
					t.Fatal(err)
				}
				record := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"kind":%q}`, os.Getpid(), claudeID, test.kind)
				if err := os.WriteFile(
					filepath.Join(sessions, fmt.Sprint(os.Getpid())+".json"), []byte(record), 0o600,
				); err != nil {
					t.Fatal(err)
				}
			}
			row := map[string]any{"directory": rig.dir, "home": home, "terminal": ""}
			for key, value := range test.row {
				row[key] = value
			}
			answers, next := append([]FakeAnswer{status(row)}, test.answers...), 0
			rig.fake.Answer = func(call FakeCall) FakeAnswer {
				next++
				if next > len(answers) {
					return FakeAnswer{Exit: 1, Text: "crosschat: unscripted " + call.Tool, Failed: true}
				}
				return answers[next-1]
			}
			type ask struct {
				row     compose.Row
				account int
				cache1H bool
			}
			var asks []ask
			rig.verbs.OpenAgent = func(
				_ context.Context, row compose.Row, account int, cache1H bool, _ io.Writer,
			) (string, string, error) {
				asks = append(asks, ask{row, account, cache1H})
				return "agent line", "moved", nil
			}
			got, err := test.run(rig.verbs)
			if err != nil {
				got = Opened{}
			}
			if errText(err) != test.wantErr || !reflect.DeepEqual(got, test.want) ||
				!reflect.DeepEqual(rig.told(t), test.asked) {
				t.Fatalf("opened %+v, %q\ntold %q\nwant %+v, %q\ntold %q",
					got, errText(err), rig.told(t), test.want, test.wantErr, test.asked)
			}
			var want []ask
			if test.account != 0 {
				want = []ask{{
					compose.Row{Kind: compose.Agent, ID: claudeID, Name: "w1", CWD: rig.dir, ConfigDir: home},
					test.account, test.cache1H,
				}}
			}
			if !reflect.DeepEqual(asks, want) {
				t.Errorf("the agent opener was asked %+v, want %+v", asks, want)
			}
			if line := got.Line(rig.verbs.Runtime.Paths); line != test.want.line {
				t.Errorf("line = %q, want %q", line, test.want.line)
			}
		})
	}
}
