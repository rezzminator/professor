package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

const fakeCrosschat = "/fake/crosschat"

const broadcastReport = "w1: not sent: no chat\ndelivered to w2\n" +
	"crosschat: call: 1 of 2 receivers did not take the message"

// routeToCrosschat turns the router on for the test with crosschat's MCP server answering by answer,
// served behind the runner seam's fake (a new one when onto is nil).
func routeToCrosschat(t *testing.T, answer chatrouter.FakeAnswer, onto *deps.FakeRunner) (*chatrouter.FakeCrosschat,
	*deps.FakeRunner,
) {
	t.Helper()
	t.Setenv(chatrouter.EnvRouter, "crosschat")
	t.Setenv(chatrouter.EnvBin, fakeCrosschat)
	if onto == nil {
		onto = &deps.FakeRunner{}
		previous := commandRunner
		commandRunner = onto
		t.Cleanup(func() { commandRunner = previous })
	}
	onto.ScriptLookPath(fakeCrosschat, fakeCrosschat, nil)
	fake := &chatrouter.FakeCrosschat{Answer: func(chatrouter.FakeCall) chatrouter.FakeAnswer { return answer }}
	fake.Serve(onto, fakeCrosschat)
	return fake, onto
}

// crosschatRuns is every way crosschat was reached: each tool call as `{tool} {args}` (declaring the
// verbs capability), then each command line run as `exec {argv}`.
func crosschatRuns(fake *chatrouter.FakeCrosschat, runner *deps.FakeRunner) []string {
	var runs []string
	for _, call := range fake.Calls() {
		runs = append(runs, fmt.Sprintf("%s %s verbs=%v", call.Tool, call.Args, call.Verbs))
	}
	starts := runner.Starts()
	for index := range starts {
		if argv := starts[index].Argv; argv[0] == fakeCrosschat && argv[1] != "mcp" {
			runs = append(runs, "exec "+strings.Join(argv[1:], " "))
		}
	}
	return runs
}

func TestChatRouterHandsVerbsToCrosschat(t *testing.T) {
	jailTest(t)
	for _, test := range []struct {
		name       string
		args       []string
		answer     chatrouter.FakeAnswer
		exec       *deps.StartOutput // the command line's run, for a verb MCP cannot carry
		wantCode   int
		wantStdout string
		wantStderr string
		wantRun    string
	}{
		{
			name: "last", args: []string{"chat", "last", "w1"}, answer: chatrouter.FakeAnswer{Text: "done"},
			wantStdout: "done\n", wantRun: `last {"args":["w1"]} verbs=true`,
		},
		{
			name: "open attaches", args: []string{"chat", "open", "w1"},
			exec:       &deps.StartOutput{Stdout: "attached\n", Stderr: "note\n"},
			wantStdout: "attached\n", wantStderr: "note\n", wantRun: "exec open w1",
		},
		{
			name: "end refused", args: []string{"chat", "end", "w1"},
			answer:   chatrouter.FakeAnswer{Exit: 3, Text: "crosschat: w1 is not running", Failed: true},
			wantCode: 3, wantStderr: "crosschat: w1 is not running\n",
			wantRun: `end {"args":["w1"]} verbs=true`,
		},
		{
			name: "ask", args: []string{"chat", "ask", "--timeout", "30", "w1", "hi"},
			answer:     chatrouter.FakeAnswer{Text: "pong"},
			wantStdout: "pong\n", wantRun: `ask {"args":["w1","hi"],"timeout":"30"} verbs=true`,
		},
		{
			name: "ask superseded", args: []string{"chat", "ask", "w1", "hi"},
			answer: chatrouter.FakeAnswer{
				Exit: 7, Failed: true,
				Text: "pong\ncrosschat: ask: message 3 to \"w1\": another message reached the chat",
				JSON: map[string]any{"outcome": "superseded", "answer": "pong"},
			},
			wantCode: 7, wantStdout: "pong\n",
			wantStderr: "pfm chat ask: another message reached w1 while this one was waiting — " +
				"the answer above is the newest one, and may be theirs\n",
			wantRun: `ask {"args":["w1","hi"]} verbs=true`,
		},
		{
			name: "ask timed out", args: []string{"chat", "ask", "w1", "hi"},
			answer:   chatrouter.FakeAnswer{Exit: 5, Failed: true, Text: "crosschat: ask: timed out"},
			wantCode: 5, wantStderr: "crosschat: ask: timed out\n", wantRun: `ask {"args":["w1","hi"]} verbs=true`,
		},
		{
			name: "call broadcast", args: []string{"chat", "call", "--then", "go", "--to", "w1,w2", "hi"},
			answer:     chatrouter.FakeAnswer{Text: "delivered to w1\ndelivered to w2"},
			wantStdout: "delivered to w1\ndelivered to w2\n",
			wantRun:    `call {"args":["hi"],"then":["go"],"to":"w1,w2"} verbs=true`,
		},
		{
			name: "call broadcast refused", args: []string{"chat", "call", "--to", "w1,w2", "hi"},
			answer: chatrouter.FakeAnswer{
				Exit: 1, Failed: true,
				Text: broadcastReport,
				JSON: map[string]any{"targets": []any{
					map[string]any{"target": "w1", "error": "no chat"}, map[string]any{"target": "w2"},
				}},
			},
			wantCode:   6,
			wantStderr: broadcastReport + "\n",
			wantRun:    `call {"args":["hi"],"to":"w1,w2"} verbs=true`,
		},
		{
			name: "call refused", args: []string{"chat", "call", "w1", "hi"},
			answer:   chatrouter.FakeAnswer{Exit: 1, Failed: true, Text: "crosschat: call: boom"},
			wantCode: 1, wantStderr: "crosschat: call: boom\n", wantRun: `call {"args":["w1","hi"]} verbs=true`,
		},
		{
			name: "call force now", args: []string{"chat", "call", "--force-now", "w1", "hi"},
			answer:     chatrouter.FakeAnswer{Text: "delivered to w1"},
			wantStdout: "delivered to w1\n", wantRun: `call {"args":["w1","hi"],"force-now":true} verbs=true`,
		},
		{
			name: "schedule set prints the id",
			args: []string{"chat", "schedule", "set", "--in", "90m", "--prompt", "ping", "w1"},
			answer: chatrouter.FakeAnswer{
				Text: `schedule 7: "w1" gets the message at tomorrow`,
				JSON: map[string]any{"schedule_id": 7, "to": "w1", "next": "tomorrow", "body": "ping"},
			},
			wantStdout: "7\n", wantRun: `schedule {"args":["set","w1"],"in":"90m","prompt":"ping"} verbs=true`,
		},
		{
			name: "schedule ls json", args: []string{"chat", "schedule", "ls", "--json"},
			answer:     chatrouter.FakeAnswer{Text: "no schedules", JSON: []any{}},
			wantStdout: "[]\n", wantRun: `schedule {"args":["ls"]} verbs=true`,
		},
		{
			name: "schedule ls", args: []string{"chat", "schedule", "ls"},
			answer: chatrouter.FakeAnswer{
				Text: "7\tw1\tsoon\t-\tping", JSON: []any{map[string]any{"schedule_id": 7}},
			},
			wantStdout: "7\tw1\tsoon\t-\tping\n", wantRun: `schedule {"args":["ls"]} verbs=true`,
		},
		{
			name: "schedule rm", args: []string{"chat", "schedule", "rm", "7"},
			answer:     chatrouter.FakeAnswer{Text: "removed schedule 7", JSON: map[string]any{"schedule_id": 7}},
			wantStdout: "removed schedule 7\n", wantRun: `schedule {"args":["rm","7"]} verbs=true`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fake, runner := routeToCrosschat(t, test.answer, nil)
			if test.exec != nil {
				runner.ScriptStartOutput([]string{fakeCrosschat, test.args[1]}, *test.exec)
			}
			var stdout, stderr bytes.Buffer
			code := run(test.args, &stdout, &stderr)
			runs := crosschatRuns(fake, runner)
			if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr ||
				!slices.Equal(runs, []string{test.wantRun}) {
				t.Fatalf("pfm %q = %d\nstdout %q\nstderr %q\nruns %q\nwant %d\nstdout %q\nstderr %q\nrun %q",
					test.args, code, stdout.String(), stderr.String(), runs,
					test.wantCode, test.wantStdout, test.wantStderr, test.wantRun)
			}
		})
	}
}

// TestChatRouterFallsThroughToPfm holds a fall-through to pfm's own answer, byte for byte the answer
// pfm gives with the switch off, crosschat's own error line dropped.
func TestChatRouterFallsThroughToPfm(t *testing.T) {
	jailTest(t)
	for _, test := range []struct {
		args    []string
		wantRun string
	}{
		{[]string{"chat", "last", "nosuch-chat"}, `last {"args":["nosuch-chat"]} verbs=true`},
		{[]string{"chat", "ask", "nosuch-chat", "hi"}, `ask {"args":["nosuch-chat","hi"]} verbs=true`},
		{
			[]string{"chat", "call", "--to", "nosuch-chat,nosuch-two", "hi"},
			`call {"args":["hi"],"to":"nosuch-chat,nosuch-two"} verbs=true`,
		},
		{
			[]string{"chat", "schedule", "set", "--in", "5m", "--prompt", "x", "nosuch-chat"},
			`schedule {"args":["set","nosuch-chat"],"in":"5m","prompt":"x"} verbs=true`,
		},
	} {
		t.Setenv(chatrouter.EnvRouter, "pfm")
		var offOut, offErr bytes.Buffer
		offCode := run(test.args, &offOut, &offErr)
		for _, code := range []int{4, 9} {
			fake, runner := routeToCrosschat(t,
				chatrouter.FakeAnswer{Exit: code, Text: "crosschat: no chat nosuch-chat", Failed: true}, nil)
			var stdout, stderr bytes.Buffer
			got := run(test.args, &stdout, &stderr)
			runs := crosschatRuns(fake, runner)
			if got != offCode || stdout.String() != offOut.String() || stderr.String() != offErr.String() ||
				!slices.Equal(runs, []string{test.wantRun}) {
				t.Fatalf(
					"crosschat exit %d: pfm %q = %d stdout %q stderr %q runs %q\nwant pfm's own %d stdout %q stderr %q",
					code, test.args, got, stdout.String(), stderr.String(), runs,
					offCode, offOut.String(), offErr.String(),
				)
			}
		}
	}
}

func TestChatRouterKeepsPfmsOwnVerbsAndRefusesAMissingBinary(t *testing.T) {
	jailTest(t)
	fake, runner := routeToCrosschat(t, chatrouter.FakeAnswer{}, nil)
	t.Setenv(chatrouter.EnvBin, "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"chat", "last", "w1"}, &stdout, &stderr); code != 1 || stdout.String() != "" ||
		stderr.String() != `pfm chat last: chat router is crosschat but no crosschat binary was found (exec: `+
			`"crosschat": executable file not found in $PATH): set CROSSCHAT_BIN or chat.crosschat_bin to it, or `+
			`set the router back to pfm (PFM_CHAT_ROUTER=pfm or chat.router "pfm")`+"\n" {
		t.Fatalf("missing binary: code %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	// whoami and status are pfm's alone: each answers as it does with the switch off, the missing
	// binary no matter.
	for _, args := range [][]string{{"chat", "whoami"}, {"chat", "status", "w1", "--json"}} {
		t.Setenv(chatrouter.EnvRouter, "pfm")
		var offOut, offErr bytes.Buffer
		offCode := run(args, &offOut, &offErr)
		t.Setenv(chatrouter.EnvRouter, "crosschat")
		stdout.Reset()
		stderr.Reset()
		code := run(args, &stdout, &stderr)
		if offOut.Len()+offErr.Len() == 0 || code != offCode || stdout.String() != offOut.String() ||
			stderr.String() != offErr.String() || len(crosschatRuns(fake, runner)) != 0 {
			t.Fatalf("%q routed: %d %q %q runs %q, want pfm's %d %q %q", args, code, stdout.String(),
				stderr.String(), crosschatRuns(fake, runner), offCode, offOut.String(), offErr.String())
		}
	}
}

func TestChatRouterListsThisMachineFromCrosschatAndLinksFromPfm(t *testing.T) {
	jailTest(t)
	testwait.ProcessClock(t, clock.NewFake(time.Unix(1_800_000_000, 0)))
	useLinks(t, twoLinks, devboxUpPiDown)
	repo := filepath.Join(t.TempDir(), ".professor")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	fake, runner := routeToCrosschat(t, chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{
		map[string]any{"address": "w1", "session_id": "s1", "name": "w1", "state": "idle", "directory": repo},
		map[string]any{"address": "w2", "session_id": "s2", "name": "w2", "state": "busy", "directory": "/elsewhere"},
	}}}, commandRunner.(*deps.FakeRunner))
	var stdout, stderr bytes.Buffer
	code := run([]string{"chat", "ls", "--json"}, &stdout, &stderr)
	want := `{"chats":[{"machine":"mac","name":"w1","session":"s1","state":"idle","dir":"` + repo + `"},` +
		`{"machine":"devbox","name":"builder","session":"builder","state":"idle",` +
		`"presence":"w1:p2 .professor idle","dir":"~/.professor","lastPrompt":"ship it"}],` +
		`"failures":[{"machine":"pi","error":` +
		`"pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)"}]}` +
		"\n"
	runs := crosschatRuns(fake, runner)
	if code != 1 || stdout.String() != want || !slices.Equal(runs, []string{`ls {"json":true} verbs=true`}) {
		t.Fatalf("pfm chat ls --json = %d\nstdout %q\nstderr %q\nruns %q\nwant 1\nstdout %q",
			code, stdout.String(), stderr.String(), runs, want)
	}
}
