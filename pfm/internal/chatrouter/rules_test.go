package chatrouter

import "testing"

func TestVerbTableMapsEveryHandedVerbAndKeepsTheRest(t *testing.T) {
	checkRequests(t, []requestRow{
		{name: "inline value", verb: "read", args: []string{"w1", "--tail=3"}, wantArgs: `{"args":["w1"],"tail":"3"}`},
		{name: "switch given a value", verb: "read", args: []string{"w1", "--condensed=false"}, wantKept: true},
		{name: "flag without its value", verb: "read", args: []string{"w1", "--tail"}, wantKept: true},
		{name: "flag pfm alone reads", verb: "read", args: []string{"w1", "--bogus"}, wantKept: true},
		{
			name: "name after the flags end", verb: "name", args: []string{"w1", "--", "-x"},
			wantArgs: `{"args":["-x"],"chat":"w1"}`,
		},
		{name: "last", verb: "last", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "capture", verb: "capture", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "unkill", verb: "unkill", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "end", verb: "end", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "end worker", verb: "end", args: []string{"--native-end-worker", "w1"}, wantKept: true},
		{name: "recover", verb: "recover", args: []string{"t-1"}, wantArgs: `{"args":["t-1"]}`},
		{name: "resolve", verb: "resolve", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "find", verb: "find", args: []string{"excerpt.txt"}, wantArgs: `{"args":["excerpt.txt"]}`},
		{name: "status", verb: "status", args: []string{"w1", "--json"}, wantKept: true},
		{
			name: "read", verb: "read", args: []string{"w1", "--tail", "5", "--condensed"},
			wantArgs: `{"args":["w1"],"condensed":true,"tail":"5"}`,
		},
		{name: "read default tail", verb: "read", args: []string{"w1"}, wantArgs: `{"args":["w1"],"tail":"1"}`},
		{name: "read json", verb: "read", args: []string{"w1", "--json"}, wantKept: true},
		{
			name:     "keys",
			verb:     "keys",
			args:     []string{"--delay", "1.5s", "--literal", "--capture", "w1", "Escape", "Enter"},
			wantArgs: `{"args":["w1","Escape","Enter"],"capture":true,"delay":"1500","literal":true}`,
		},
		{name: "keys bad delay", verb: "keys", args: []string{"--delay", "soon", "w1", "Enter"}, wantKept: true},
		{name: "name", verb: "name", args: []string{"w1", "builder"}, wantArgs: `{"args":["builder"],"chat":"w1"}`},
		{name: "kill", verb: "kill", args: []string{"w1"}, wantArgs: `{"args":["w1"]}`},
		{name: "kill self", verb: "kill", args: []string{"self"}, wantKept: true},
		{name: "last of me", verb: "last", args: []string{"me"}, wantKept: true},
		{name: "open after a separator", verb: "open", args: []string{"--", "--w1"}, wantKept: true},
		// pfm's branch stops reading flags at its name: "--cwd /x" is part of the name, not a directory.
		{name: "branch named past a flag", verb: "branch", args: []string{"fork", "--cwd", "/x"}, wantKept: true},
		{name: "kill exit", verb: "kill", args: []string{"w1", "--exit"}, wantKept: true},
		{name: "history", verb: "history", args: []string{"abc", "5"}, wantArgs: `{"args":["abc","5"]}`},
		{name: "history whole", verb: "history", args: []string{"abc"}, wantArgs: `{"args":["abc"]}`},
		{name: "history worded count", verb: "history", args: []string{"abc", "all"}, wantKept: true},
		{name: "history project slug", verb: "history", args: []string{"abc", "5", "slug"}, wantKept: true},
		{
			name: "save", verb: "save", args: []string{"/out.md"}, inputs: caller,
			wantArgs: `{"args":["/out.md"],"chat":"` + self + `"}`,
		},
		{name: "save a transcript", verb: "save", args: []string{"/out.md", "/t.jsonl"}, wantKept: true},
		{
			name: "space", verb: "space", args: []string{"glass"}, inputs: caller,
			wantArgs: `{"args":["glass"],"chat":"` + self + `"}`,
		},
		{name: "space home", verb: "space", wantArgs: `{}`},
		{
			name: "reload", verb: "reload", args: []string{
				"--model", "opus", "--effort", "high", "--new", "--then", "go",
				"--force",
			}, inputs: caller,
			wantArgs: `{"chat":"` + self + `","effort":"high","force":true,"model":"opus","new":true,"then":["go"]}`,
		},
		{name: "reload account", verb: "reload", args: []string{"--account", "2"}, wantKept: true},
		{name: "reload cache", verb: "reload", args: []string{"--cache", "1h"}, wantKept: true},
		{
			name: "branch", verb: "branch", args: []string{"--cwd", "/w", "fork-1"}, inputs: caller,
			wantArgs: `{"chat":"` + self + `","directory":"/w","name":"fork-1"}`,
		},
		{
			name: "branch by session", verb: "branch", args: []string{"--session-id", "s-1", "--name", "f"},
			inputs: caller, wantArgs: `{"chat":"s-1","name":"f"}`,
		},
		{name: "branch engine", verb: "branch", args: []string{"--engine", "cx"}, wantKept: true},
		{name: "ls", verb: "ls", args: []string{"--all", "--json"}, wantArgs: `{"json":true}`},
		{name: "ls reap", verb: "ls", args: []string{"--reap"}, wantKept: true},
		{name: "modal", verb: "modal", args: []string{"w1"}, wantKept: true},
		{name: "whoami", verb: "whoami", wantKept: true},
		{name: "help", verb: "help", wantKept: true},
	})
}
