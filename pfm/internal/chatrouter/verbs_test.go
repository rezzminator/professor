package chatrouter

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/mcpserv"
)

func TestNewVerbsReadsTheSwitchFromTheStartConfigWhenTheFileBreaks(t *testing.T) {
	t.Setenv(EnvRouter, "")
	path := filepath.Join(t.TempDir(), "pfm.config.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	runtime := pfmconfig.Runtime{Config: pfmconfig.Config{Path: path}}
	var warnings bytes.Buffer
	_, on, err := NewVerbs(pfmVerbs{}, runtime, &deps.FakeRunner{}, &warnings).Route()
	want := "pfm: chat router: re-read config: parse config " + path + " at byte 2: invalid character 'b' " +
		"looking for beginning of object key string; the config loaded at start decides\n"
	if on || err != nil || warnings.String() != want {
		t.Fatalf("Route() on %v err %v warnings %q, want pfm's code, no error, warnings %q (config %s)",
			on, err, warnings.String(), want, path)
	}
}

// pfmVerbs is pfm's own verb layer standing behind the decorator: it answers with a fixed mark.
type pfmVerbs struct{ mcpserv.ChatVerbs }

func (pfmVerbs) Last(context.Context, chat.LastRequest) (chat.LastResult, error) {
	return chat.LastResult{Text: "from pfm"}, nil
}

func (pfmVerbs) Status(context.Context, chat.StatusRequest) (headless.Status, error) {
	return headless.Status{Name: "from pfm"}, nil
}

func (pfmVerbs) Capture(context.Context, string, int) (chat.Captured, error) {
	return chat.Captured{Text: "from pfm"}, nil
}

func (pfmVerbs) Keys(context.Context, string, chat.KeysRequest) (chat.Keyed, error) {
	return chat.Keyed{Sent: chat.KeysSent{Screen: "from pfm"}}, nil
}

// decorated is the decorator over pfmVerbs, crosschat answering by answer when on.
func decorated(on bool, answer FakeAnswer) (Verbs, *FakeCrosschat) {
	runner := &deps.FakeRunner{}
	fake := &FakeCrosschat{Answer: func(FakeCall) FakeAnswer { return answer }}
	if on {
		fake.Serve(runner, "/bin/cc")
	}
	return Verbs{
		ChatVerbs: pfmVerbs{},
		Route:     func() (Router, bool, error) { return Router{Bin: "/bin/cc", Runner: runner}, on, nil },
	}, fake
}

func TestVerbsAskCrosschatAndFallThroughToPfm(t *testing.T) {
	ctx := context.Background()
	type outcome struct {
		Text string
		Err  string
	}
	for _, test := range []struct {
		name     string
		on       bool
		answer   FakeAnswer
		call     func(Verbs) outcome
		wantCall string // the tool call crosschat served, "" none
		want     outcome
	}{
		{
			"last", true,
			FakeAnswer{JSON: map[string]any{"address": "w1", "answer": "done"}},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "w1"})
				return outcome{r.Text, errText(err)}
			},
			`last {"args":["w1"],"json":true}`,
			outcome{Text: "done"},
		},
		{
			"last switch off", false,
			FakeAnswer{},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "w1"})
				return outcome{r.Text, errText(err)}
			},
			"",
			outcome{Text: "from pfm"},
		},
		{
			"last no such chat", true,
			FakeAnswer{Exit: 4, Text: "crosschat: no chat w1", Failed: true},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "w1"})
				return outcome{r.Text, errText(err)}
			},
			`last {"args":["w1"],"json":true}`,
			outcome{Text: "from pfm"},
		},
		{
			"last not running", true,
			FakeAnswer{Exit: 3, Text: "crosschat: w1 is not running", Failed: true},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "w1"})
				return outcome{r.Text, errText(err)}
			},
			`last {"args":["w1"],"json":true}`,
			outcome{Err: "w1 is not running"},
		},
		{
			"last without an address names the target", true,
			FakeAnswer{JSON: map[string]any{"answer": "done"}},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "w1"})
				return outcome{r.Chat.Name, errText(err)}
			},
			`last {"args":["w1"],"json":true}`,
			outcome{Text: "w1"},
		},
		{
			"last of self stays pfm's", true,
			FakeAnswer{JSON: map[string]any{"address": "self", "answer": "never"}},
			func(v Verbs) outcome {
				r, err := v.Last(ctx, chat.LastRequest{Target: "self"})
				return outcome{r.Text, errText(err)}
			},
			"",
			outcome{Text: "from pfm"},
		},
		{
			"status stays pfm's", true,
			FakeAnswer{JSON: map[string]any{"name": "w1", "state": "idle"}},
			func(v Verbs) outcome {
				s, err := v.Status(ctx, chat.StatusRequest{Target: "w1"})
				return outcome{s.Name, errText(err)}
			},
			"",
			outcome{Text: "from pfm"},
		},
		{
			"capture", true,
			FakeAnswer{Text: "screen\n"},
			func(v Verbs) outcome { r, err := v.Capture(ctx, "w1", 40); return outcome{r.Text, errText(err)} },
			`capture {"args":["w1"],"tail":"40"}`,
			outcome{Text: "screen\n"},
		},
		{
			"capture no terminal", true,
			FakeAnswer{Exit: 9, Text: "crosschat: headless", Failed: true},
			func(v Verbs) outcome { r, err := v.Capture(ctx, "w1", 40); return outcome{r.Text, errText(err)} },
			`capture {"args":["w1"],"tail":"40"}`,
			outcome{Text: "from pfm"},
		},
		{
			"keys", true,
			FakeAnswer{Text: "after\n"},
			func(v Verbs) outcome {
				r, err := v.Keys(ctx, "w1", chat.KeysRequest{
					Keys: []string{"Escape", "Enter"}, Delay: 250 * time.Millisecond,
					Literal: true, Capture: true,
				})
				return outcome{r.Sent.Screen, errText(err)}
			},
			`keys {"args":["w1","Escape","Enter"],"capture":true,"delay":"250","literal":true}`,
			outcome{Text: "after\n"},
		},
		{
			"call", true,
			FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "queued"}},
			func(v Verbs) outcome {
				r, handled, err := v.Call(ctx, chat.CallRequest{Target: "w1", Message: "hi"}, "s-0")
				return outcome{r.Message + " " + map[bool]string{true: "handled"}[handled], errText(err)}
			},
			`call {"args":["w1","hi"],"from":"s-0","json":true}`,
			outcome{Text: "queued to w1 handled"},
		},
		{
			"call forced now with steers", true,
			FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "delivered"}},
			func(v Verbs) outcome {
				r, handled, err := v.Call(ctx, chat.CallRequest{
					Target: "w1", Message: "hi", ForceNow: true, Then: []string{"go on", "wrap up"},
				}, "s-0")
				return outcome{r.Message + " " + map[bool]string{true: "handled"}[handled], errText(err)}
			},
			`call {"args":["w1","hi"],"force-now":true,"from":"s-0","json":true,"then":["go on","wrap up"]}`,
			outcome{Text: "delivered to w1 handled"},
		},
		{
			"call requiring idle stays pfm's", true,
			FakeAnswer{},
			func(v Verbs) outcome {
				_, handled, err := v.Call(ctx, chat.CallRequest{Target: "w1", Message: "hi", RequireIdle: true}, "s-0")
				return outcome{map[bool]string{true: "handled", false: "pfm's"}[handled], errText(err)}
			},
			"",
			outcome{Text: "pfm's"},
		},
		{
			"call ambiguous", true,
			FakeAnswer{Exit: 2, Text: "crosschat: w1 matches w1a, w1b", Failed: true},
			func(v Verbs) outcome {
				_, _, err := v.Call(ctx, chat.CallRequest{Target: "w1", Message: "hi"}, "")
				var refusal pfmcall.Refusal
				if errors.As(err, &refusal) {
					return outcome{refusal.Status, refusal.Message}
				}
				return outcome{Err: errText(err)}
			},
			`call {"args":["w1","hi"],"json":true}`,
			outcome{Text: "ambiguous", Err: "w1 matches w1a, w1b"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			verbs, fake := decorated(test.on, test.answer)
			got := test.call(verbs)
			served := ""
			if calls := fake.Calls(); len(calls) == 1 && calls[0].Verbs {
				served = calls[0].Tool + " " + calls[0].Args
			} else if len(calls) > 0 {
				t.Fatalf("calls = %+v, want at most one, declaring %s", calls, VerbsCapability)
			}
			if !reflect.DeepEqual(got, test.want) || served != test.wantCall {
				t.Fatalf("got %+v call %q\nwant %+v call %q", got, served, test.want, test.wantCall)
			}
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
