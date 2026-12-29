package chatrouter

import (
	"context"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/spawn"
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

// A fork in Herdr is answered before its own pane records its seat, so its line promises no `pfm ls` row yet; one
// in tmux is listed from its server on.
func TestBranchLineNamesTheForksPlace(t *testing.T) {
	detached := chat.CallTarget{Backend: spawn.BackendTmux, SocketPath: "/run/cc-1-2-3", Pane: "%0"}
	for _, test := range []struct {
		name   string
		seat   chat.CallTarget
		engine pfmengine.ID
		model  string
		want   string
	}{
		{
			name: "herdr", engine: pfmengine.Claude, model: "opus", seat: chat.CallTarget{Backend: spawn.BackendHerdr, SocketPath: "/h.sock", Pane: "w1:p2"},
			want: `Branched a1000000… as "fork" into Herdr pane w1:p2 (socket /h.sock) — starting; ` +
				`open it with pfm chat open "fork".`,
		},
		{
			name: "tmux", engine: pfmengine.Claude, model: "opus", seat: detached,
			want: `Branched a1000000… as "fork" on opus into detached socket cc-1-2-3 — waiting in pfm ls; ` +
				`open later with pfm chat open "fork".`,
		},
		{
			name: "no model to name", engine: pfmengine.Claude, seat: detached,
			want: `Branched a1000000… as "fork" into detached socket cc-1-2-3 — waiting in pfm ls; ` +
				`open later with pfm chat open "fork".`,
		},
		{
			name: "a Codex fork names no model", engine: pfmengine.Codex, model: "opus", seat: detached,
			want: `Branched a1000000… as "fork" into detached socket cc-1-2-3 — waiting in pfm ls; ` +
				`open later with pfm chat open "fork".`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := Born{Seat: test.seat}.BranchLine(test.engine, "a1000000", "fork", test.model)
			if got != test.want {
				t.Fatalf("the branch line = %q, want %q", got, test.want)
			}
		})
	}
}
