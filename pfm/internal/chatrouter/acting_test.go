package chatrouter

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/tmux"
)

func acting(t *testing.T) *pfmconfig.Runtime {
	t.Helper()
	return &pfmconfig.Runtime{Paths: paths.Values{StateDB: filepath.Join(t.TempDir(), "pfm.db")}}
}

func resolvedAs(state, terminal string) FakeAnswer {
	return FakeAnswer{JSON: map[string]any{
		"chat_id": "c-1", "session_id": "s-1", "engine": "claude", "state": state, "terminal": terminal,
	}}
}

func done(outcome string) FakeAnswer { return FakeAnswer{JSON: map[string]any{"outcome": outcome}} }

// Each lifecycle verb resolves its target, acts on the session id, and words crosschat's refusal as pfm's.
// A kill's worker can close the pane before crosschat has answered; the line names the pane all the same.
func TestLifecycleVerbsActOnTheResolvedSession(t *testing.T) {
	pane := resolvedAs("idle", "tmux:/run/tmux/cc-seat:%7")
	herdrPane := resolvedAs("idle", "herdr:/h.sock:t7")
	notRunning := FakeAnswer{Exit: 3, Text: "crosschat: not running", Failed: true}
	unknown := FakeAnswer{Exit: 4, Text: `crosschat: no chat matches "w1"`, Failed: true}
	kill := func(target string) func(Verbs) (string, error) {
		return func(v Verbs) (string, error) { return v.Kill(context.Background(), target) }
	}
	end := func(v Verbs) (string, error) { return v.End(context.Background(), "w1") }
	unkill := func(v Verbs) (string, error) { return v.Unkill(context.Background(), "w1") }
	name := func(v Verbs) (string, error) {
		return v.Name(tmux.WithClientRunner(context.Background(), &deps.FakeRunner{}), "w1", "Fix")
	}
	exit := func(v Verbs) (string, error) {
		return v.Exit(context.Background(), headless.Chat{ID: "s-1"})
	}
	const (
		resolveW1 = `resolve {"args":["w1"]}`
		closing   = "killed s-1\tclosing pane %7 on socket cc-seat"
		closingIn = "killed s-1\tclosing pane w1:p4 on socket /h.sock"
		delisted  = "killed s-1\tde-listed only, no live pane closed"
	)
	for _, test := range []struct {
		name    string
		run     func(Verbs) (string, error)
		answers []FakeAnswer
		asked   []string
		want    string
		code    int
		message string
	}{
		{
			name: "kill stops now", run: kill("w1"), answers: []FakeAnswer{pane, done("pending")},
			asked: []string{resolveW1, `kill {"args":["s-1"],"now":true}`}, want: closing,
		},
		{
			name: "kill self waits for the turn", run: kill("self"), answers: []FakeAnswer{pane, done("pending")},
			asked: []string{`resolve {"args":["self"]}`, `kill {"args":["s-1"]}`}, want: closing,
		},
		{
			name: "kill in Herdr", run: kill("w1"), answers: []FakeAnswer{herdrPane, done("pending")},
			asked: []string{resolveW1, `kill {"args":["s-1"],"now":true}`}, want: closingIn,
		},
		{
			name: "kill self in Herdr", run: kill("self"), answers: []FakeAnswer{herdrPane, done("pending")},
			asked: []string{`resolve {"args":["self"]}`, `kill {"args":["s-1"]}`}, want: closingIn,
		},
		{
			name: "exit in Herdr", run: exit, answers: []FakeAnswer{herdrPane, done("pending")},
			asked: []string{`resolve {"args":["s-1"]}`, `kill {"args":["s-1"]}`}, want: closingIn,
		},
		{
			name: "kill in Herdr of an ended chat only hides it", run: kill("w1"),
			answers: []FakeAnswer{herdrPane, done("hidden")},
			asked:   []string{resolveW1, `kill {"args":["s-1"],"now":true}`}, want: delisted,
		},
		{
			name: "kill of an ended chat only hides it", run: kill("w1"),
			answers: []FakeAnswer{pane, done("hidden")},
			asked:   []string{resolveW1, `kill {"args":["s-1"],"now":true}`}, want: delisted,
		},
		{
			name: "kill of nobody", run: kill("w1"), answers: []FakeAnswer{unknown},
			asked: []string{resolveW1}, code: 4, message: `no chat named "w1"`,
		},
		{
			name: "kill of a name two chats answer to", run: kill("w1"),
			answers: []FakeAnswer{{Exit: 2, Text: "crosschat: w1 matches 2 chats", Failed: true}},
			asked:   []string{resolveW1}, code: pfmcall.CodeAmbiguous, message: "w1 matches 2 chats",
		},
		{
			name: "exit is a kill at turn end", run: exit, answers: []FakeAnswer{pane, done("pending")},
			asked: []string{`resolve {"args":["s-1"]}`, `kill {"args":["s-1"]}`}, want: closing,
		},
		{
			name: "end", run: end, answers: []FakeAnswer{pane, done("stopped")},
			asked: []string{resolveW1, `end {"args":["s-1"]}`}, want: "s-1",
		},
		{
			name: "end of an ended chat", run: end, answers: []FakeAnswer{pane, notRunning},
			asked: []string{resolveW1, `end {"args":["s-1"]}`}, code: 3, message: `"w1" is not running`,
		},
		{
			name: "unkill", run: unkill, answers: []FakeAnswer{pane, done("restored")},
			asked: []string{resolveW1, `unkill {"args":["s-1"]}`}, want: "s-1",
		},
		{
			name: "unkill of a chat never killed", run: unkill, answers: []FakeAnswer{pane, done("none")},
			asked: []string{resolveW1, `unkill {"args":["s-1"]}`},
			code:  1, message: "s-1 is not killed; nothing was unkilled",
		},
		{
			name: "name", run: name, answers: []FakeAnswer{pane, {}},
			asked: []string{resolveW1, `name {"args":["Fix"],"chat":"s-1"}`}, want: "s-1",
		},
		{
			name: "name of an ended chat", run: name, answers: []FakeAnswer{resolvedAs("ended", "")},
			asked: []string{resolveW1}, code: 3, message: `"w1" is not running`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, fake := over(t, acting(t), test.answers...)
			verbs.HerdrPanes = func(context.Context, string) (map[string]HerdrPane, error) {
				for _, call := range fake.Calls() {
					if call.Tool == "kill" {
						return nil, nil // the kill's worker was quicker: Herdr no longer lists the pane
					}
				}
				return map[string]HerdrPane{"t7": {ID: "w1:p4"}}, nil
			}
			got, err := test.run(verbs)
			_, code, message := refused(err)
			if got != test.want || code != test.code || message != test.message {
				t.Errorf("got %q, code %d, %q; want %q, %d, %q", got, code, message, test.want, test.code, test.message)
			}
			if asked := asked(t, fake); !reflect.DeepEqual(asked, test.asked) {
				t.Errorf("asked %q, want %q", asked, test.asked)
			}
		})
	}
}

// A renamed tmux chat carries its exact name in the option the status line and the window hook read.
func TestNameStoresTheExactNameOnTheChatsWindow(t *testing.T) {
	var ran []string
	runner := &deps.FakeRunner{}
	runner.Handle(nil, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		ran = append(ran, strings.Join(call.Argv, " "))
		return deps.RunResult{}, nil
	})
	verbs, _ := over(t, acting(t), resolvedAs("idle", "tmux:/run/tmux/cc-seat:%7"), FakeAnswer{})
	if _, err := verbs.Name(tmux.WithClientRunner(context.Background(), runner), "w1", "Fix"); err != nil {
		t.Fatal(err)
	}
	want := []string{"tmux -S /run/tmux/cc-seat set-option -t %7 @pfm_chat_name Fix ; " +
		"rename-window -t %7 Fix ; set-window-option -t %7 allow-rename off"}
	if !reflect.DeepEqual(ran, want) {
		t.Fatalf("tmux ran %q, want %q", ran, want)
	}
}
