package chatrouter

import (
	"context"
	"reflect"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A fork is one `branch` of the parent on the account and in the folder its caller chose; the parent's model and
// effort stay crosschat's to hand on.
func TestBranchForksTheParentUnderPfmsLaunchLine(t *testing.T) {
	parent := FakeAnswer{JSON: map[string]any{
		"chat_id": "c0", "session_id": claudeID, "engine": "claude", "state": "idle",
	}}
	const look = `resolve {"args":["` + claudeID + `"]} at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3`
	const fork = `branch {"chat":"` + claudeID + `","directory":"{dir}","home":"{home}/.cc/2","json":true,"name":"w1-branch","terminal":"tmux"}` + tmuxPlace
	for _, test := range []struct {
		name    string
		answers []FakeAnswer
		want    []string
		born    string
		wantErr string
	}{
		{
			name: "forked", want: []string{look, fork}, born: "c2",
			answers: []FakeAnswer{parent, {JSON: map[string]any{
				"address": "w1-branch", "chat_id": "c2", "terminal": "tmux:/run/cc-1-2-3:%0",
			}}},
		},
		{
			name: "no such parent", want: []string{look}, wantErr: `no chat named "` + claudeID + `"`,
			answers: []FakeAnswer{{Exit: 4, Text: "crosschat: no chat matches it", Failed: true}},
		},
		{
			name: "refused by crosschat", want: []string{look, fork}, wantErr: "branch: no turn yet",
			answers: []FakeAnswer{parent, {Exit: 1, Text: "crosschat: branch: no turn yet", Failed: true}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t, test.answers...)
			got, err := rig.verbs.Branch(context.Background(), BranchRequest{
				LaunchInput: LaunchInput{
					Engine: pfmengine.Claude, Account: 2, Directory: rig.dir, Name: "w1-branch", BranchOf: claudeID,
				},
				Terminal: inTmux(),
			})
			_, _, message := refused(err)
			if got.ChatID != test.born || message != test.wantErr || !reflect.DeepEqual(rig.told(t), test.want) {
				t.Fatalf("Branch = %q, %q\ntold %q\nwant %q, %q\ntold %q",
					got.ChatID, message, rig.told(t), test.born, test.wantErr, test.want)
			}
		})
	}
}
