package chatrouter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFillCarriesNewsLaunchAndCallsMessages(t *testing.T) {
	launch := Inputs{Launch: Launch{
		Engine: "claude", Directory: "/work/app", Home: "/homes/cc1", Bin: "claude-bin", Terminal: "tmux",
		Env: []string{"PLUGIN_LOG_DIR=/logs"}, Args: []string{"--settings", "{}"},
	}}
	resolved := `"bin":"claude-bin","directory":"/work/app","engine":"claude","env":["PLUGIN_LOG_DIR=/logs"],` +
		`"home":"/homes/cc1",`
	checkRequests(t, []requestRow{
		{
			name: "new named by flag", verb: "new", args: []string{
				"--name", "w1", "--model", "opus", "--effort", "high", "fix it",
			}, inputs: launch,
			wantArgs: `{"args":["fix it","--","--settings","{}"],` + resolved + `"name":"w1","terminal":"tmux"}`,
		},
		{
			name: "new attached", verb: "new", args: []string{"w1", "--attach", "fix", "it"}, inputs: launch,
			wantArgs: `{"args":["fix it","--","--settings","{}"],"attach":true,` + resolved +
				`"name":"w1","terminal":"tmux"}`,
			wantArgv: []string{
				"new", "--attach", "--bin", "claude-bin", "--directory", "/work/app", "--engine", "claude",
				"--env", "PLUGIN_LOG_DIR=/logs", "--home", "/homes/cc1", "--name", "w1", "--terminal", "tmux", "fix it",
				"--", "--settings", "{}",
			},
		},
		{
			name: "new without a prompt", verb: "new", args: []string{"w1"},
			inputs:   Inputs{Launch: Launch{Engine: "codex", Directory: "/work/app"}},
			wantArgs: `{"directory":"/work/app","engine":"codex","name":"w1"}`,
		},
		{
			name: "new with a prompt file", verb: "new", args: []string{"w1", "--prompt-file", "/p.md"},
			inputs: launch,
			wantArgs: `{"args":["--","--settings","{}"],` + resolved +
				`"name":"w1","prompt-file":"/p.md","terminal":"tmux"}`,
		},
		{
			name: "new with an agent role", verb: "new", args: []string{"--name", "w1", "--agent-role", "x"},
			inputs: launch, wantKept: true,
		},
		{name: "new switched", verb: "new", args: []string{"--name", "w1", "--switch"}, inputs: launch, wantKept: true},
		{name: "new awaited", verb: "new", args: []string{"--name", "w1", "--await"}, inputs: launch, wantKept: true},
		{
			name: "new timed", verb: "new", args: []string{"--name", "w1", "--timeout", "30"}, inputs: launch,
			wantKept: true,
		},
		{name: "new unresolved", verb: "new", args: []string{"--name", "w1"}, wantKept: true},
		{name: "new without a name", verb: "new", inputs: launch, wantKept: true},
		{name: "new with a dash prompt", verb: "new", args: []string{"w1", "--", "-x"}, inputs: launch, wantKept: true},
		{
			name: "call", verb: "call", args: []string{"w1", "hello", "there"}, inputs: caller,
			wantArgs: `{"args":["w1","hello there"],"from":"` + self + `"}`,
		},
		{name: "call unsigned", verb: "call", args: []string{"--allow-unsigned", "w1", "hi"}, wantKept: true},
		{
			name: "call now", verb: "call", args: []string{"--now", "w1", "hi"}, inputs: caller,
			wantArgs: `{"args":["w1","hi"],"force-now":true,"from":"` + self + `"}`,
		},
		{
			name: "call force now", verb: "call", args: []string{"--force-now", "w1", "hi"},
			wantArgs: `{"args":["w1","hi"],"force-now":true}`,
		},
		{
			name: "call then", verb: "call", args: []string{"--then", "a", "--then", "b", "w1", "hi"},
			wantArgs: `{"args":["w1","hi"],"then":["a","b"]}`,
		},
		{
			name: "call to many", verb: "call", args: []string{"--to", "w1, w2,,w1", "--to", "w3", "hi", "all"},
			wantArgs: `{"args":["hi all"],"to":"w1,w2,w3"}`,
		},
		{name: "call empty then", verb: "call", args: []string{"--then", "", "w1", "hi"}, wantKept: true},
		{name: "call to self", verb: "call", args: []string{"--to", "w1,self", "hi"}, wantKept: true},
		{name: "call to blanks", verb: "call", args: []string{"--to", " , ", "hi"}, wantKept: true},
		{name: "call to without a message", verb: "call", args: []string{"--to", "w1"}, wantKept: true},
		{name: "call blank message", verb: "call", args: []string{"w1", "  "}, wantKept: true},
		{
			name: "call from a file", verb: "call", args: []string{"--file", "/m.txt", "w1"},
			wantArgs: `{"args":["w1"],"file":"/m.txt"}`,
		},
		{
			name: "call to from a file", verb: "call", args: []string{"--to", "w1,w2", "--file", "/m.txt"},
			wantArgs: `{"file":"/m.txt","to":"w1,w2"}`,
		},
		{
			name: "call file with a blank message", verb: "call", args: []string{"--file", "/m.txt", "w1", " "},
			wantArgs: `{"args":["w1"],"file":"/m.txt"}`,
		},
		{name: "call file and a message", verb: "call", args: []string{"--file", "/m.txt", "w1", "hi"}, wantKept: true},
		{
			name: "call file given twice", verb: "call", args: []string{"--file", "/a", "--file", "/b", "w1"},
			wantKept: true,
		},
		{name: "call empty file", verb: "call", args: []string{"--file", "", "w1", "hi"}, wantKept: true},
		{name: "call file after target", verb: "call", args: []string{"w1", "--file", "/m.txt"}, wantKept: true},
		{name: "call without a message", verb: "call", args: []string{"w1"}, wantKept: true},
		{
			name: "ask", verb: "ask", args: []string{"--timeout", "30", "--settle=2", "--now", "w1", "hi", "there"},
			wantArgs: `{"args":["w1","hi there"],"now":true,"settle":"2","timeout":"30"}`,
		},
		{name: "ask plain", verb: "ask", args: []string{"w1", "hi"}, wantArgs: `{"args":["w1","hi"]}`},
		{
			name: "ask forever", verb: "ask", args: []string{"--timeout", "0", "w1", "hi"},
			wantArgs: `{"args":["w1","hi"],"timeout":"0"}`,
		},
		{name: "ask blank message", verb: "ask", args: []string{"w1", "  "}, wantKept: true},
		{name: "ask negative timeout", verb: "ask", args: []string{"--timeout", "-1", "w1", "hi"}, wantKept: true},
		{name: "ask negative settle", verb: "ask", args: []string{"--settle", "-1", "w1", "hi"}, wantKept: true},
		{name: "ask worded timeout", verb: "ask", args: []string{"--timeout", "soon", "w1", "hi"}, wantKept: true},
		{name: "ask json", verb: "ask", args: []string{"--json", "w1", "hi"}, wantKept: true},
		{name: "ask progress", verb: "ask", args: []string{"--progress", "w1", "hi"}, wantKept: true},
		{name: "ask without a message", verb: "ask", args: []string{"w1"}, wantKept: true},
		{name: "ask dash message", verb: "ask", args: []string{"w1", "--now"}, wantKept: true},
		{
			name: "schedule set", verb: "schedule", args: []string{"set", "--in", "90m", "--prompt", "ping", "w1"},
			wantArgs: `{"args":["set","w1"],"in":"90m","prompt":"ping"}`,
		},
		{
			name: "schedule set for the caller", verb: "schedule",
			args:     []string{"set", "--every", "weekly", "--prompt=x"},
			inputs:   caller,
			wantArgs: `{"args":["set"],"chat":"` + self + `","every":"weekly","prompt":"x"}`,
		},
		{
			name: "schedule set for nobody", verb: "schedule", args: []string{"set", "--at", "09:00", "--prompt", "x"},
			wantKept: true,
		},
		{
			name: "schedule set without a time", verb: "schedule", args: []string{"set", "--prompt", "x", "w1"},
			wantKept: true,
		},
		{
			name: "schedule set two times", verb: "schedule",
			args: []string{"set", "--in", "5m", "--at", "09:00", "--prompt", "x", "w1"}, wantKept: true,
		},
		{
			name: "schedule set blank prompt", verb: "schedule",
			args: []string{"set", "--in", "5m", "--prompt", " ", "w1"}, wantKept: true,
		},
		{
			name: "schedule set two chats", verb: "schedule",
			args: []string{"set", "--in", "5m", "--prompt", "x", "a", "b"}, wantKept: true,
		},
		{
			name: "schedule set json", verb: "schedule",
			args: []string{"set", "--in", "5m", "--prompt", "x", "w1", "--json"}, wantKept: true,
		},
		{name: "schedule ls", verb: "schedule", args: []string{"ls"}, wantArgs: `{"args":["ls"]}`},
		{name: "schedule ls json", verb: "schedule", args: []string{"ls", "--json"}, wantArgs: `{"args":["ls"]}`},
		{name: "schedule ls with a word", verb: "schedule", args: []string{"ls", "x"}, wantKept: true},
		{name: "schedule ls with a time", verb: "schedule", args: []string{"ls", "--in", "5m"}, wantKept: true},
		{name: "schedule rm", verb: "schedule", args: []string{"rm", "7"}, wantArgs: `{"args":["rm","7"]}`},
		{name: "schedule rm zero", verb: "schedule", args: []string{"rm", "0"}, wantKept: true},
		{name: "schedule rm word", verb: "schedule", args: []string{"rm", "x"}, wantKept: true},
		{name: "schedule rm json", verb: "schedule", args: []string{"rm", "7", "--json"}, wantKept: true},
		{name: "schedule bare", verb: "schedule", wantKept: true},
		{name: "schedule unknown", verb: "schedule", args: []string{"drop"}, wantKept: true},
	})
}

func TestFillCallResolvesARelativeFileFromPfmsWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	checkRequests(t, []requestRow{{
		name: "call file by relative path", verb: "call", args: []string{"--file", "m.txt", "w1"},
		wantArgs: `{"args":["w1"],"file":"` + filepath.Join(cwd, "m.txt") + `"}`,
	}})
}
