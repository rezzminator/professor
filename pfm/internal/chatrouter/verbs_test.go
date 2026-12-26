package chatrouter

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

// over is the verb layer over a crosschat answering each tool call in turn; pfm's index holds one name,
// old, for session s-old, and cannot be read for the name unreadable.
func over(t *testing.T, runtime *pfmconfig.Runtime, answers ...FakeAnswer) (Verbs, *FakeCrosschat) {
	t.Helper()
	bin := installed(t, filepath.Join(t.TempDir(), "crosschat"))
	state := t.TempDir() // the kill ledger is found through the environment
	t.Setenv(paths.EnvStateDB, filepath.Join(state, "pfm.db"))
	t.Setenv(paths.EnvCacheDB, filepath.Join(state, "cache.db"))
	next := 0
	fake := &FakeCrosschat{Answer: func(call FakeCall) FakeAnswer {
		next++
		if next > len(answers) {
			t.Errorf("crosschat was asked %s %s, which no answer is written for", call.Tool, call.Args)
			return FakeAnswer{Exit: 1, Text: "unscripted", Failed: true}
		}
		return answers[next-1]
	}}
	return Verbs{
		Verbs:  chat.Verbs{Runtime: runtime, Warnings: io.Discard},
		Env:    &paths.MapEnv{Values: map[string]string{EnvBin: bin}},
		Record: func(context.Context, fleetdb.CommsEvent) error { return nil },
		Runner: fake.Runner(bin, &deps.FakeRunner{}),
		Session: func(_ context.Context, name string) (string, error) {
			switch name {
			case "old":
				return "s-old", nil
			case "unreadable":
				return "", errors.New("the index could not be read")
			}
			return "", nil
		},
	}, fake
}

// asked is every tool call served, as `{tool} {args}`.
func asked(t *testing.T, fake *FakeCrosschat) []string {
	t.Helper()
	lines := []string{}
	for _, call := range fake.Calls() {
		if !call.Verbs {
			t.Errorf("%s was asked by a client that did not declare %s", call.Tool, VerbsCapability)
		}
		lines = append(lines, call.Tool+" "+call.Args)
	}
	return lines
}

// refused is err as both doors read it: a refusal's status and code before its words.
func refused(err error) (status string, code int, message string) {
	var refusal chat.Refusal
	if errors.As(err, &refusal) {
		return refusal.Status, refusal.Code, refusal.Message
	}
	return "", 0, errText(err)
}

// Every failing exit is refused in pfm's words, never handed to pfm's old code, and a name crosschat
// does not know is asked for once more by the session pfm's index holds for it.
func TestVerbsWordEveryRefusalAndFindOldNames(t *testing.T) {
	unknown := FakeAnswer{Exit: 4, Text: `crosschat: no chat matches "x"`, Failed: true}
	screen := FakeAnswer{JSON: map[string]any{"screen": "a\nb"}}
	const first = `capture {"args":["w1"]}`
	for _, test := range []struct {
		name        string
		target      string
		answers     []FakeAnswer
		wantAsked   []string
		wantText    string
		wantStatus  string
		wantCode    int
		wantMessage string
	}{
		{name: "answered", target: "w1", answers: []FakeAnswer{screen}, wantAsked: []string{first}, wantText: "a\nb\n"},
		{
			name: "no such chat", target: "w1", answers: []FakeAnswer{unknown}, wantAsked: []string{first},
			wantStatus: "not_found", wantCode: 4, wantMessage: `no chat named "w1"`,
		},
		{
			name: "an old name", target: "old", answers: []FakeAnswer{unknown, screen},
			wantAsked: []string{`capture {"args":["old"]}`, `capture {"args":["s-old"]}`}, wantText: "a\nb\n",
		},
		{
			name: "an old name crosschat cannot find either", target: "old", answers: []FakeAnswer{unknown, unknown},
			wantAsked:  []string{`capture {"args":["old"]}`, `capture {"args":["s-old"]}`},
			wantStatus: "not_found", wantCode: 4, wantMessage: `no chat named "old"`,
		},
		{
			name: "an index that cannot be read", target: "unreadable", answers: []FakeAnswer{unknown},
			wantAsked: []string{`capture {"args":["unreadable"]}`}, wantMessage: "the index could not be read",
		},
		{
			name: "not running", target: "w1", wantAsked: []string{first},
			answers:    []FakeAnswer{{Exit: 3, Text: "crosschat: chat 9 is not running", Failed: true}},
			wantStatus: "dead", wantCode: 3, wantMessage: `"w1" is not running`,
		},
		{
			name: "no terminal", target: "w1", wantAsked: []string{first},
			answers:    []FakeAnswer{{Exit: 9, Text: "crosschat: w1 has no terminal", Failed: true}},
			wantStatus: "dead", wantCode: 3, wantMessage: "w1 has no terminal",
		},
		{
			name: "ambiguous", target: "w1", wantAsked: []string{first},
			answers:    []FakeAnswer{{Exit: 2, Text: `crosschat: "w1" matches 2 chats: a, b`, Failed: true}},
			wantStatus: "ambiguous", wantCode: 2, wantMessage: `"w1" matches 2 chats: a, b`,
		},
		{
			name: "a usage error is not an ambiguous name", target: "w1", wantAsked: []string{first},
			answers:     []FakeAnswer{{Exit: 2, Text: "crosschat capture: --lines wants a number\nusage: capture <chat>", Failed: true}},
			wantMessage: "capture: --lines wants a number\nusage: capture <chat>",
		},
		{
			name: "failed", target: "w1", wantAsked: []string{first},
			answers:     []FakeAnswer{{Exit: 1, Text: "note\ncrosschat: tmux is gone", Failed: true}},
			wantMessage: "tmux is gone",
		},
		{
			name: "a word like a flag", target: "--w1", answers: []FakeAnswer{screen},
			wantAsked: []string{`capture {"args":["--","--w1"]}`}, wantText: "a\nb\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, fake := over(t, nil, test.answers...)
			captured, err := verbs.Capture(context.Background(), test.target, 0)
			status, code, message := refused(err)
			if captured.Text != test.wantText || status != test.wantStatus || code != test.wantCode ||
				message != test.wantMessage || !reflect.DeepEqual(asked(t, fake), test.wantAsked) {
				t.Fatalf("Capture = %q, refused %q %d %q, asked %q\nwant %q, %q %d %q, asked %q",
					captured.Text, status, code, message, asked(t, fake),
					test.wantText, test.wantStatus, test.wantCode, test.wantMessage, test.wantAsked)
			}
		})
	}
}

func TestAFoundChatIsAddressedBySessionElsePane(t *testing.T) {
	values := paths.Values{TmuxDir: "/run/tmux"}
	for _, test := range []struct {
		name  string
		found headless.Chat
		want  string
	}{
		{"a session", headless.Chat{ID: "s-1", Socket: "cc-1", Pane: "%0"}, "s-1"},
		{"a pane", headless.Chat{Socket: "cc-1", Pane: "%0"}, "tmux:/run/tmux/cc-1:%0"},
		{"neither", headless.Chat{Socket: "cc-1"}, ""},
		{"a Herdr seat", headless.Chat{Backend: "herdr", Socket: "/run/herdr", Pane: "p1"}, ""},
	} {
		if got, err := FoundAddress(test.found, values); err != nil || got != test.want {
			t.Errorf("%s: %q, %v; want %q", test.name, got, err, test.want)
		}
	}
}

func TestSelfIsTheChatTheRequestCameFrom(t *testing.T) {
	verbs, fake := over(t, nil, FakeAnswer{JSON: map[string]any{"screen": "x"}}, FakeAnswer{JSON: map[string]any{}})
	scoped := chat.WithResolvedSelf(context.Background(), headless.Chat{ID: "s-me"})
	if _, err := verbs.Capture(scoped, "self", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := verbs.Capture(context.Background(), "me", 0); err != nil {
		t.Fatal(err)
	}
	// Without one crosschat finds the caller itself, by the process that asks.
	want := []string{`capture {"args":["s-me"]}`, `capture {"args":["me"]}`}
	if got := asked(t, fake); !reflect.DeepEqual(got, want) {
		t.Fatalf("asked %q, want %q", got, want)
	}
}

func TestLastGivesOnlyASettledAnswer(t *testing.T) {
	for _, test := range []struct {
		name    string
		row     map[string]any
		want    string
		wantErr string
	}{
		{"answered", map[string]any{"address": "w1", "answer": "done", "answered_at": 7}, "done", ""},
		{"an answer with no text", map[string]any{"address": "w1", "answer": "", "answered_at": 7}, "", ""},
		{
			"not answered",
			map[string]any{"address": "planner", "answered_at": 0},
			"",
			`chat has not answered: "planner"`,
		},
		{"no address", map[string]any{"answered_at": 0}, "", `chat has not answered: "w1"`},
		{
			"a Codex turn running", map[string]any{
				"address": "w1", "answer": "older", "answered_at": 7, "engine": "codex", "state": "busy",
			}, "", `chat "w1" is ` + chat.ErrTurnInProgress.Error(),
		},
		{
			"a Claude turn running", map[string]any{
				"address": "w1", "answer": "older", "answered_at": 7, "engine": "claude", "state": "busy",
			}, "older", "",
		},
	} {
		verbs, fake := over(t, nil, FakeAnswer{JSON: test.row})
		got, err := verbs.Last(context.Background(), chat.LastRequest{Target: "w1"})
		if got.Text != test.want || errText(err) != test.wantErr {
			t.Errorf("%s: Last = %q, %q; want %q, %q", test.name, got.Text, errText(err), test.want, test.wantErr)
		}
		if want := []string{`last {"args":["w1"],"json":true}`}; !reflect.DeepEqual(asked(t, fake), want) {
			t.Errorf("%s: asked %q, want %q", test.name, asked(t, fake), want)
		}
	}
}

func TestCaptureCutsToTheLastRows(t *testing.T) {
	for _, test := range []struct {
		tail    int
		want    string
		wantCut bool
	}{{0, "a\nb\nc\n", false}, {2, "b\nc\n", true}, {3, "a\nb\nc\n", false}, {4, "a\nb\nc\n", false}} {
		verbs, _ := over(t, nil, FakeAnswer{JSON: map[string]any{"screen": "a\nb\nc\n  \n"}})
		got, err := verbs.Capture(context.Background(), "w1", test.tail)
		if err != nil || got.Text != test.want || got.Truncated != test.wantCut {
			t.Errorf("Capture tail %d = %q cut %v, %v; want %q cut %v", test.tail, got.Text, got.Truncated, err,
				test.want, test.wantCut)
		}
	}
}

func TestKeysCountsWhatLandedAndShowsTheScreen(t *testing.T) {
	verbs, fake := over(t, nil,
		FakeAnswer{JSON: map[string]any{
			"chat_id": "c1", "address": "planner", "terminal": "tmux:/t/cc-1:%2", "screen": "after",
		}},
		FakeAnswer{Exit: 1, Text: "crosschat: no key Foo", Failed: true})
	got, err := verbs.Keys(context.Background(), "w1", chat.KeysRequest{
		Keys: []string{"Escape", "--raw"}, Delay: 250 * time.Millisecond, Literal: true, Capture: true,
	})
	want := chat.Keyed{
		Chat: headless.Chat{Name: "planner"},
		Seat: chat.CallTarget{
			Backend:    "tmux",
			SocketPath: "/t/cc-1",
			Pane:       "%2",
		},
		Sent:   chat.KeysSent{Count: 2, Screen: "after\n"},
		Landed: true,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Keys = %+v, %v; want %+v", got, err, want)
	}
	got, err = verbs.Keys(context.Background(), "w1", chat.KeysRequest{Keys: []string{"Foo"}})
	if errText(err) != "no key Foo" || got.Landed || got.Sent.Count != 0 {
		t.Fatalf("refused Keys = %+v, %v; want nothing landed", got, err)
	}
	wantAsked := []string{
		`keys {"args":["--","w1","Escape","--raw"],"capture":true,"delay":"250","literal":true}`,
		`keys {"args":["w1","Foo"],"delay":"0"}`,
	}
	if !reflect.DeepEqual(asked(t, fake), wantAsked) {
		t.Fatalf("asked %q, want %q", asked(t, fake), wantAsked)
	}
}
