package chatrouter

import (
	"strings"
	"testing"
)

// The fake takes the flags the real crosschat's usage lists for a verb, and refuses any other as it would.
func TestFakeCrosschatRefusesAFlagCrosschatDoesNotTake(t *testing.T) {
	for _, test := range []struct {
		verb  string
		flags map[string]any
		want  string
	}{
		{verb: "reload", flags: map[string]any{"typed": true, "home": "/h"}},
		{verb: "reload", flags: map[string]any{"attach": true}, want: `fake crosschat: reload takes no --attach`},
		{verb: "open", flags: map[string]any{"detached": true, "terminal": "tmux"}},
		{verb: "open", flags: map[string]any{"hold": true}, want: `fake crosschat: open takes no --hold`},
	} {
		request := newRequest(test.verb, test.flags, "c1")
		_, err := readCommand(request.Argv())
		if errText(err) != test.want {
			t.Errorf("%q = %q, want %q", request.Argv(), errText(err), test.want)
		}
		if test.verb == "open" {
			continue // its MCP server serves no verb that takes a terminal
		}
		verbs, _ := over(t, nil, FakeAnswer{Text: "done"})
		server, err := verbs.connect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, err = server.ask(t.Context(), request)
		server.close()
		if (err == nil) != (test.want == "") || err != nil && !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s over MCP = %v, want %q", test.verb, err, test.want)
		}
	}
}
