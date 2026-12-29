package chatrouter

import (
	"context"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/headless"
)

// An error newer than the last answer makes an idle chat an errored one; an older one leaves it idle.
func TestStatusReadsCrosschatsChatAsPfms(t *testing.T) {
	facts := func(errorAt int) FakeAnswer {
		return FakeAnswer{JSON: map[string]any{
			"name": "w1", "engine": "claude", "state": "idle", "session_id": "s-1", "directory": "/work",
			"terminal": "tmux:/run/tmux/cc-seat:%7", "last_answer": "two\n words", "last_entry": "A two words",
			"idle_seconds": 9,
			"last_error":   "overloaded", "last_error_at": errorAt, "last_answer_at": 5,
		}}
	}
	want := headless.Status{
		Name: "w1", State: headless.StateError, Engine: pfmengine.Claude, CWD: "/work", SessionID: "s-1",
		Socket: "cc-seat", IdleSeconds: 9, Error: "overloaded", Last: "A two words",
	}
	idle := want
	idle.State, idle.Error = headless.StateIdle, ""
	verbs, fake := over(t, acting(t), facts(6), facts(4))
	for _, expected := range []headless.Status{want, idle} {
		got, err := verbs.Status(context.Background(), chat.StatusRequest{Target: "w1"})
		if err != nil || got != expected {
			t.Errorf("Status = %+v, %v; want %+v", got, err, expected)
		}
	}
	if calls := asked(t, fake); len(calls) != 2 || calls[0] != `status {"args":["w1"],"json":true}` {
		t.Errorf("asked %q, want the plain status twice", calls)
	}
}

// A summary asked of a named engine still runs on the model pfm has set for that engine.
func TestStatusSummaryTakesTheNamedEnginesModel(t *testing.T) {
	runtime := acting(t)
	runtime.Config.Ask.Prefs = map[pfmengine.ID]pfmconfig.EnginePrefs{pfmengine.Codex: {Model: "set-model"}}
	verbs, fake := over(t, runtime, FakeAnswer{JSON: map[string]any{"name": "w1", "engine": "claude", "state": "idle"}})
	request := chat.StatusRequest{Target: "w1", Summary: true, Engine: pfmengine.Codex}
	if _, err := verbs.Status(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	want := `status {"args":["w1"],"engine":"codex","json":true,"model":"set-model","summary":true}`
	if calls := asked(t, fake); len(calls) != 1 || calls[0] != want {
		t.Errorf("asked %q, want %q", calls, want)
	}
}

// Background agents outlive a chat's turn: crosschat reads it idle, Herdr's pane at work. A turn crosschat
// sees running stands against a pane that lags behind it.
func TestStatusAndLsKeepAChatWithBackgroundAgentsWorking(t *testing.T) {
	for _, test := range []struct{ crosschat, pane, want string }{
		{"idle", "working", headless.StateWorking},
		{"idle", "blocked", headless.StateBlocked},
		{"idle", "done", headless.StateIdle},
		{"busy", "idle", headless.StateWorking},
	} {
		chat1 := map[string]any{
			"name": "w1", "engine": "claude", "state": test.crosschat, "session_id": "s-1", "directory": "/work",
			"terminal": "herdr:/h.sock:t7", "idle_seconds": 9,
		}
		verbs, _ := over(t, acting(t), FakeAnswer{JSON: chat1}, FakeAnswer{JSON: map[string]any{"chats": []any{chat1}}})
		verbs.HerdrPanes = func(context.Context, string) (map[string]HerdrPane, error) {
			return map[string]HerdrPane{"t7": {ID: "w1:p2", State: test.pane}}, nil
		}
		status, err := verbs.Status(t.Context(), chat.StatusRequest{Target: "w1"})
		if err != nil || status.State != test.want || status.State != headless.StateIdle && status.IdleSeconds != 0 {
			t.Errorf("%+v: status %q, idle %d s, %v", test, status.State, status.IdleSeconds, err)
		}
		listed, err := verbs.Chats(t.Context(), ChatsRequest{})
		if err != nil || len(listed.Rows) != 1 || listed.Rows[0].State != test.want {
			t.Errorf("%+v: ls rows %+v, %v", test, listed.Rows, err)
		}
	}
}
