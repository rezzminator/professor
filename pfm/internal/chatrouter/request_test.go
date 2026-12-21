package chatrouter

import (
	"encoding/json"
	"slices"
	"testing"
)

// requestRow is one pfm command line and what RequestFor makes of it.
type requestRow struct {
	name     string
	verb     string
	args     []string
	inputs   Inputs
	wantArgs string   // "" with wantKept
	wantKept bool     // the verb stays pfm's
	wantArgv []string // set: an exec verb, run as this command line
}

const self = "11111111-2222-3333-4444-555555555555"

var caller = Inputs{Caller: self}

// checkRequests runs each row through ParseVerb and RequestFor, and an exec row through Argv.
func checkRequests(t *testing.T, rows []requestRow) {
	t.Helper()
	for index := range rows {
		test := &rows[index]
		t.Run(test.name, func(t *testing.T) {
			parsed, ok := ParseVerb(test.verb, test.args)
			var request Request
			if ok {
				request, ok = RequestFor(parsed, test.inputs)
			}
			if !ok {
				if !test.wantKept {
					t.Fatalf("%s %q kept in pfm, want tool %s %s", test.verb, test.args, test.verb, test.wantArgs)
				}
				return
			}
			args, err := json.Marshal(request.Args)
			if err != nil || test.wantKept || request.Tool != test.verb || string(args) != test.wantArgs {
				t.Fatalf("%s %q = tool %s %s (%v), want tool %s %s (kept %v)",
					test.verb, test.args, request.Tool, args, err, test.verb, test.wantArgs, test.wantKept)
			}
			if request.Exec != (test.wantArgv != nil) {
				t.Fatalf("%s %q exec = %v, want %v", test.verb, test.args, request.Exec, test.wantArgv != nil)
			}
			if argv := request.Argv(); test.wantArgv != nil && !slices.Equal(argv, test.wantArgv) {
				t.Fatalf("%s %q argv\n got %q\nwant %q", test.verb, test.args, argv, test.wantArgv)
			}
		})
	}
}

func TestRequestArgvRunsWhatMCPCannotCarry(t *testing.T) {
	checkRequests(t, []requestRow{
		{
			name: "open", verb: "open", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`,
			wantArgv: []string{"open", "w1"},
		},
		{name: "open restored", verb: "open", args: []string{"--restored", "w1"}, wantKept: true},
		{
			name: "switch", verb: "switch", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`,
			wantArgv: []string{"switch", "w1"},
		},
		{
			name:     "stream",
			verb:     "stream",
			args:     []string{"w1", "--filter", "err", "--margin", "2", "--from-start", "--raw", "--no-follow"},
			wantArgs: `{"args":["w1"],"filter":"err","from-start":true,"margin":"2","no-follow":true,"raw":true}`,
			wantArgv: []string{
				"stream", "--filter", "err", "--from-start", "--margin", "2", "--no-follow", "--raw", "w1",
			},
		},
		{name: "watch", verb: "watch", args: []string{"w1", "--once"}, wantKept: true},
	})
}
