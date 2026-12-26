package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/resolve"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// noSuchChat is crosschat's answer to a name it does not know.
var noSuchChat = chatrouter.FakeAnswer{Exit: 4, Text: "crosschat: no chat matches it", Failed: true}

// emptyCrosschat is a crosschat with no chats, asked by a caller that is none.
func emptyCrosschat(call chatrouter.FakeCall) chatrouter.FakeAnswer {
	if call.Tool == "whoami" {
		return chatrouter.FakeAnswer{Exit: 2, Text: "crosschat: whoami: the caller is not a chat", Failed: true}
	}
	return noSuchChat
}

// showsChat is a crosschat whose one chat, id, runs idle in terminal, where open shows it.
func showsChat(id, terminal string) func(chatrouter.FakeCall) chatrouter.FakeAnswer {
	return func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		socket, _, _ := strings.Cut(strings.TrimPrefix(terminal, "tmux:"), ":")
		switch call.Tool {
		case "status":
			return chatrouter.FakeAnswer{JSON: map[string]any{
				"address":    id,
				"chat_id":    id,
				"session_id": id,
				"engine":     "claude",
				"state":      "idle",
				"terminal":   terminal,
			}}
		case "open":
			return chatrouter.FakeAnswer{JSON: map[string]any{
				"terminal": terminal, "attach": []string{"tmux", "-S", socket, "attach"},
			}}
		}
		return emptyCrosschat(call)
	}
}

// serveCrosschat puts a crosschat answering by answer under the command runner for the test, and returns
// every tool call it served as `{tool} {args}`.
func serveCrosschat(t *testing.T, answer func(chatrouter.FakeCall) chatrouter.FakeAnswer) func() []string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "crosschat")
	if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(chatrouter.EnvBin, bin)
	fake := &chatrouter.FakeCrosschat{Answer: answer}
	previous := commandRunner
	commandRunner = fake.Runner(bin, previous)
	t.Cleanup(func() { commandRunner = previous })
	return func() []string {
		var asked []string
		for _, call := range fake.Calls() {
			asked = append(asked, call.Tool+" "+call.Args)
		}
		slices.Sort(asked) // a broadcast's calls run at once
		return asked
	}
}

func TestChatVerbsAnswerFromCrosschat(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "h.sock") // no Herdr answers there
	jailTest(t)
	t.Setenv("CHAT_SENDER_SESSION", "")
	callTo := func(address string, sent chatrouter.FakeAnswer) func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
			if call.Tool == "call" && strings.Contains(call.Args, address) {
				return sent
			}
			return chatrouter.FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "delivered"}}
		}
	}
	always := func(answer chatrouter.FakeAnswer) func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return func(chatrouter.FakeCall) chatrouter.FakeAnswer { return answer }
	}
	nobody := func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		if call.Tool == "whoami" {
			return chatrouter.FakeAnswer{Exit: 2, Text: "crosschat: in no chat", Failed: true}
		}
		return chatrouter.FakeAnswer{JSON: map[string]any{"to": "w1", "delivery": "delivered"}}
	}
	const agentID = "77777777-7777-4777-8777-777777777777"
	agentHome, agentPID := t.TempDir(), os.Getpid()
	for file, content := range map[string]string{
		filepath.Join(agentHome, "sessions", fmt.Sprintf("%d.json", agentPID)): fmt.Sprintf(
			`{"pid":%d,"sessionId":%q,"kind":"bg"}`, agentPID, agentID),
		filepath.Join(jailPaths(t).ProcRoot, fmt.Sprint(agentPID), "stat"): fmt.Sprintf(
			"%d (claude) S 1%s\n", agentPID, strings.Repeat(" 0", 50)),
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var unsigned bytes.Buffer
	writeUnsignedCallWarning(&unsigned)
	for _, test := range []struct {
		name       string
		args       []string
		answer     func(chatrouter.FakeCall) chatrouter.FakeAnswer
		wantCode   int
		wantStdout string
		wantStderr string
		wantAsked  []string
	}{
		{
			name: "last", args: []string{"last", "w1"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"answer": "done", "answered_at": 1}}),
			wantStdout: "done\n", wantAsked: []string{`last {"args":["w1"],"json":true}`},
		},
		{
			name: "last with no answer", args: []string{"last", "w1"},
			answer:   always(chatrouter.FakeAnswer{JSON: map[string]any{"answered_at": 0}}),
			wantCode: 3, wantStderr: "pfm chat last: \"w1\" has not answered yet\n",
			wantAsked: []string{`last {"args":["w1"],"json":true}`},
		},
		{
			name: "capture", args: []string{"capture", "w1"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"screen": "one\ntwo"}}),
			wantStdout: "one\ntwo\n", wantAsked: []string{`capture {"args":["w1"]}`},
		},
		{
			name: "keys", args: []string{"keys", "--delay", "10ms", "--capture", "w1", "Escape", "Enter"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"screen": "after"}}),
			wantStdout: "w1\t2 key(s)\tEscape Enter\nafter\n",
			wantAsked:  []string{`keys {"args":["w1","Escape","Enter"],"capture":true,"delay":"10"}`},
		},
		{
			name: "keys of a closed chat", args: []string{"keys", "w1", "Enter"},
			answer:   always(chatrouter.FakeAnswer{Exit: 3, Text: "crosschat: it ended", Failed: true}),
			wantCode: 3, wantStderr: "pfm chat keys: \"w1\" is not running\n",
			wantAsked: []string{`keys {"args":["w1","Enter"],"delay":"120"}`},
		},
		{
			name: "modal", args: []string{"modal", "w1", "deny", "2"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"keys": 3}}),
			wantStdout: "modal denied on w1\n",
			wantAsked:  []string{`keys {"args":["w1","Down","Down","Enter"],"delay":"200"}`},
		},
		{
			name: "modal on its first choice", args: []string{"modal", "w1", "deny", "0"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"keys": 1}}),
			wantStdout: "modal denied on w1\n", wantAsked: []string{`keys {"args":["w1","Enter"],"delay":"200"}`},
		},
		{
			name: "call", args: []string{"call", "--now", "--then", "go", "w1", "--hi", "there"},
			answer:     callTo("nobody", noSuchChat),
			wantStdout: "delivered to w1\n",
			wantAsked: []string{
				`call {"args":["--","w1","--hi there"],"force-now":true,"json":true,"then":["go"]}`, `whoami {"json":true}`,
			},
		},
		{
			name: "call refused by crosschat", args: []string{"call", "w1", "hi"},
			answer:   callTo("w1", chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: call: boom", Failed: true}),
			wantCode: 6, wantStderr: "pfm chat call: call: boom\n",
			wantAsked: []string{`call {"args":["w1","hi"],"json":true}`, `whoami {"json":true}`},
		},
		{
			name: "call from nobody", args: []string{"call", "w1", "hi"}, answer: nobody, wantCode: 6,
			wantStderr: "refusing to send an UNSIGNED message: this process derived no identity of its own, so the " +
				"recipient would be asked to act on an instruction from nobody. If this ran DETACHED " +
				"(setsid/nohup/disowned), that is why: detaching severs the process chain the handle is recovered " +
				"from. Send from the chat itself, state the identity (CHAT_SENDER_SESSION=$(pfm whoami) " +
				"CHAT_SENDER_LABEL=<label> <command>), or pass --allow-unsigned to send it anyway\n",
			wantAsked: []string{`resolve {"args":["w1"]}`, `whoami {"json":true}`},
		},
		{
			name: "call from nobody, allowed", args: []string{"call", "--allow-unsigned", "w1", "hi"}, answer: nobody,
			wantStdout: "delivered to w1\n", wantStderr: unsigned.String(),
			wantAsked: []string{`call {"args":["w1","hi"],"json":true}`, `whoami {"json":true}`},
		},
		{
			name: "broadcast", args: []string{"call", "--to", "w1,ghost", "hi"}, answer: callTo("ghost", noSuchChat),
			wantCode: 6, wantStdout: "=== w1: delivered\ndelivered to w1\n",
			wantStderr: "=== ghost: FAILED (exit 4)\npfm chat: no chat named \"ghost\"\n" +
				"pfm chat call: broadcast delivered 1/2; not delivered: ghost\n",
			wantAsked: []string{
				`call {"args":["ghost","hi"],"json":true}`, `call {"args":["w1","hi"],"json":true}`, `whoami {"json":true}`, `whoami {"json":true}`,
			},
		},
		{
			name: "reload", args: []string{"reload", "--5m", "--then", "go on"},
			answer: always(chatrouter.FakeAnswer{Text: "reloading w1", JSON: map[string]any{
				"chat_id": "c1", "engine": "claude",
			}}),
			wantStdout: "pfm chat reload: reload scheduled in place (reloading w1)\n",
			wantAsked: []string{
				`reload {"chat":"c1","env":["CACHE_LIVE_CONTROL_MAIN_TTL=5m"],"then":["go on"]}`, `whoami {"json":true}`,
			},
		},
		{
			name: "reload to an account outside the roster", args: []string{"reload", "--account", "99"},
			answer:   always(chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "c1", "engine": "claude"}}),
			wantCode: 2, wantStderr: "pfm chat reload: requested Claude account 99 is not in the configured roster\n",
			wantAsked: []string{`whoami {"json":true}`},
		},
		{
			name: "reload outside a chat", args: []string{"reload"},
			answer:   always(chatrouter.FakeAnswer{Exit: 2, Text: "crosschat: in no chat", Failed: true}),
			wantCode: 1, wantStderr: "pfm chat reload: couldn't identify this chat: in no chat\n",
			wantAsked: []string{`whoami {"json":true}`},
		},
		{
			name: "status", args: []string{"status", "w1"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "engine": "claude", "state": "busy", "model": "m",
			}}),
			wantStdout: "w1\tworking\tidle=0s\tcc\tm\n", wantAsked: []string{`status {"args":["w1"],"json":true}`},
		},
		{
			name: "status with summary and ask", args: []string{"status", "w1", "--summary", "--ask", "--engine", "claude", "--model", "m"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "engine": "claude", "state": "busy", "model": "m",
				"summary": "cache now keys the last exchange", "ask": "running tests",
			}}),
			wantStdout: "w1\tworking\tidle=0s\tcc\tm\nsummary: cache now keys the last exchange\nask: running tests\n",
			wantAsked:  []string{`status {"args":["w1"],"ask":true,"engine":"claude","json":true,"model":"m","summary":true}`},
		},
		{
			name: "status engine without summary or ask", args: []string{"status", "w1", "--engine", "claude"},
			answer:     always(chatrouter.FakeAnswer{}),
			wantCode:   2,
			wantStderr: "pfm chat status: --engine and --model require --summary or --ask\n",
		},
		{
			name: "status of an ended chat", args: []string{"status", "w1"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "engine": "codex", "state": "ended",
			}}),
			wantCode: 3, wantStdout: "w1\tdead\tidle=0s\tcx\n",
			wantAsked: []string{`status {"args":["w1"],"json":true}`},
		},
		{
			name: "status with a kept summary", args: []string{"status", "w1", "--summary", "--engine", "claude", "--model", "m"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "engine": "claude", "state": "busy", "model": "m",
				"summary": "cache now keys the last exchange", "summary_cached": true,
			}}),
			wantStdout: "w1\tworking\tidle=0s\tcc\tm\nsummary(cached): cache now keys the last exchange\n",
			wantAsked:  []string{`status {"args":["w1"],"engine":"claude","json":true,"model":"m","summary":true}`},
		},
		{
			name: "status of a lost chat", args: []string{"status", "w1"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"address": "w1", "name": "w1", "engine": "codex", "state": "ended", "end_reason": "lost",
			}}),
			wantCode: 3, wantStdout: "w1\tdead\tidle=0s\tcx\trestart loss unknown\n",
			wantAsked: []string{`status {"args":["w1"],"json":true}`},
		},
		{
			name: "read", args: []string{"read", "w1", "--tail", "3"},
			answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				if call.Tool == "read" {
					return chatrouter.FakeAnswer{Text: `[{"role":"user","text":"hi"},{"role":"tool","tool":"Bash","text":"ls"}]`}
				}
				return chatrouter.FakeAnswer{JSON: map[string]any{
					"session_id": "s1", "name": "w1", "engine": "claude", "transcript_path": "/t.jsonl",
				}}
			},
			wantStdout: "user: hi\ntool: Bash ls\n",
			wantAsked:  []string{`read {"args":["s1"],"json":true,"tail":"4"}`, `status {"args":["w1"],"json":true}`},
		},
		{
			name: "read of a chat with no transcript", args: []string{"read", "w1"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"name": "w1", "engine": "claude"}}),
			wantCode:   3,
			wantStderr: "pfm chat read: \"w1\" has not written a transcript yet\n",
			wantAsked:  []string{`status {"args":["w1"],"json":true}`},
		},
		{
			name: "resolve on a Herdr seat", args: []string{"resolve", "w1"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"session_id": "s1", "engine": "claude", "state": "idle", "terminal": "herdr:" + socket + ":term_1",
			}}),
			wantStdout: socket + "\t\ts1\n", wantAsked: []string{`resolve {"args":["w1"]}`},
		},
		{
			name: "resolve of an ended chat", args: []string{"resolve", "w1"},
			answer:     always(chatrouter.FakeAnswer{JSON: map[string]any{"state": "ended", "engine": "claude"}}),
			wantCode:   4,
			wantStderr: "pfm chat: no chat named \"w1\"\n",
			wantStdout: "w1\tnot-found\n",
			wantAsked:  []string{`resolve {"args":["w1"]}`},
		},
		{
			name: "whoami", args: []string{"whoami"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"name": "w1", "session_id": "s1", "engine": "claude", "terminal": "herdr:" + socket + ":term_1",
			}}),
			wantStdout: "w1\n", wantAsked: []string{`whoami {"json":true}`},
		},
		{
			name: "whoami label", args: []string{"whoami", "--label"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"name": "Captured Label", "session_id": "s1", "engine": "claude", "terminal": "herdr:" + socket + ":term_1",
			}}),
			wantStdout: "Captured Label\n", wantAsked: []string{`whoami {"json":true}`},
		},
		{
			name: "whoami outside a chat", args: []string{"whoami"},
			answer:     always(chatrouter.FakeAnswer{Exit: 2, Text: "crosschat: in no chat", Failed: true}),
			wantCode:   1,
			wantStderr: resolve.ErrNotInChat.Error() + "\n",
			wantAsked:  []string{`whoami {"json":true}`},
		},
		{
			name: "recover", args: []string{"recover", "t1"},
			answer: always(chatrouter.FakeAnswer{Text: "recovered t1\nrollout: /r\nfolder: /c/recovered-t1\n" +
				"messages: 4\ncarried through compaction: 2\nmalformed lines: 1\n"}),
			wantStdout: "messages=4 carried=2 malformed=1\nrecovered thread t1\n  /c/recovered-t1/brief.md\n" +
				"  /c/recovered-t1/compaction-memory.md\n  /c/recovered-t1/transcript.md\n" +
				"\nBrief a replacement seat with:\n  pfm chat call <socket> 'RECOVERY: read /c/recovered-t1/brief.md, " +
				"then compaction-memory.md, then the end of transcript.md.'\n",
			wantAsked: []string{`recover {"args":["t1"]}`},
		},
		{
			name: "history", args: []string{"history", "s1", "1", "-p"},
			answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				if call.Tool == "history" {
					return chatrouter.FakeAnswer{Text: "/p/s1.jsonl\nrest"}
				}
				return chatrouter.FakeAnswer{Text: `[{"role":"user","text":"old"},` +
					`{"role":"assistant","text":"new","at":"2026-01-02T03:04:05Z"}]`}
			},
			wantStdout: "== /p/s1.jsonl · last 1 messages ==\n\n───── 2026-01-02T03:04:05.000Z · assistant ─────\nnew\n",
			wantAsked: []string{
				`history {"args":["s1"],"project":"-p"}`,
				`read {"args":["/p/s1.jsonl"],"json":true,"tail":"1073741824"}`,
			},
		},
		{
			name: "switch to a background agent", args: []string{"switch", "w1"},
			answer: always(chatrouter.FakeAnswer{JSON: map[string]any{
				"chat_id": "c1", "session_id": agentID, "name": "w1", "engine": "claude", "state": "idle", "home": agentHome,
			}}),
			wantStdout: "w1 runs as a Claude background agent, in no terminal\treach it with pfm chat open w1\n",
			wantAsked:  []string{`status {"args":["w1"],"json":true}`},
		},
		{
			name: "history of nothing", args: []string{"history", "s1", "1", "-p"},
			answer:     always(chatrouter.FakeAnswer{Exit: 1, Text: "crosschat: no transcript", Failed: true}),
			wantCode:   1,
			wantStderr: "pfm chat history: no transcript\n",
			wantAsked:  []string{`history {"args":["s1"],"project":"-p"}`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			asked := serveCrosschat(t, test.answer)
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"chat"}, test.args...), &stdout, &stderr)
			if code != test.wantCode || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr ||
				!slices.Equal(asked(), test.wantAsked) {
				t.Fatalf("pfm chat %q = %d\nstdout %q\nstderr %q\nasked %q\nwant %d\nstdout %q\nstderr %q\nasked %q",
					test.args, code, stdout.String(), stderr.String(), asked(),
					test.wantCode, test.wantStdout, test.wantStderr, test.wantAsked)
			}
		})
	}
}

// A missing crosschat is one error naming the fix at every moved verb, never pfm's old code.
func TestChatVerbsSayHowToInstallAMissingCrosschat(t *testing.T) {
	root := jailTest(t)
	t.Setenv(chatrouter.EnvBin, "")
	bin := filepath.Join(root, "home", ".local", "share", "crosschat", "bin", "crosschat")
	host := &deps.FakeRunner{} // a launch looks for its engine first
	host.ScriptLookPath("claude", "/opt/claude", nil)
	previous := commandRunner
	commandRunner = host
	t.Cleanup(func() { commandRunner = previous })
	excerpt := filepath.Join(root, "excerpt.txt")
	if err := os.WriteFile(
		excerpt,
		[]byte("a long distinctive sentence carried across the registry\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	missing := "crosschat is not usable at " + bin + ": stat " + bin + ": no such file or directory" +
		" — install it with `make -C pfm host-install` in the Professor clone\n"
	for _, test := range []struct {
		args     []string
		wantCode int
		wantErr  string
	}{
		{[]string{"last", "w1"}, 1, "pfm chat last: " + missing},
		{[]string{"capture", "w1"}, 1, "pfm chat capture: " + missing},
		{[]string{"keys", "w1", "Enter"}, 1, "pfm chat keys: " + missing},
		{[]string{"modal", "w1", "deny", "1"}, 1, "pfm chat modal: " + missing},
		{[]string{"call", "w1", "hi"}, 6, "pfm chat call: " + missing},
		{[]string{"reload"}, 1, "pfm chat reload: " + missing},
		{[]string{"ask", "w1", "hi"}, 1, "pfm chat ask: " + missing},
		{[]string{"name", "w1", "n"}, 1, "pfm chat name: " + missing},
		{[]string{"kill", "w1"}, 1, "pfm chat kill: " + missing},
		{[]string{"unkill", "w1"}, 1, "pfm chat unkill: " + missing},
		{[]string{"end", "w1"}, 1, "pfm chat end: " + missing},
		{[]string{"schedule", "rm", "3"}, 1, "pfm chat schedule rm: " + missing},
		{[]string{"schedule", "ls"}, 1, "pfm chat schedule ls: " + missing},
		{[]string{"status", "w1"}, 1, "pfm chat status: " + missing},
		{[]string{"find", excerpt}, 2, "pfm chat find: " + missing},
		{[]string{"read", excerpt}, 2, "pfm chat read: " + missing},
		{[]string{"new", "--name", "w1", "--cwd", root}, 1, "pfm chat new: " + missing},
		{[]string{"open", "w1"}, 1, "pfm chat open: " + missing},
		{[]string{"switch", "w1"}, 1, "pfm chat switch: " + strings.TrimSpace(missing) + "\n"},
		{[]string{"branch", "--engine", "claude", "--session-id", "s1"}, 1, "pfm chat branch: resolve parent session: " + missing},
		{[]string{"space", "glass"}, 1, "pfm chat space: " + missing},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"chat"}, test.args...), &stdout, &stderr); code != test.wantCode ||
			stderr.String() != test.wantErr {
			t.Errorf("pfm chat %q = %d, stderr %q; want %d, %q", test.args, code, stderr.String(), test.wantCode,
				test.wantErr)
		}
	}
}

// TestChatFollowersRunCrosschatsCommandLine: stream and watch are long, so they run crosschat's command
// line with pfm's flags and end on its exit code; a watch hook reads crosschat's facts under pfm's names.
func TestChatFollowersRunCrosschatsCommandLine(t *testing.T) {
	for _, test := range []struct {
		name       string
		args       []string
		exit       int
		wantArgv   []string
		wantStdout string
		wantStderr string
	}{
		{
			name: "stream", args: []string{"stream", "w1", "--no-follow", "--margin", "2"},
			wantArgv:   []string{"stream", "--margin", "2", "--no-follow", "w1"},
			wantStdout: "line\n",
		},
		{
			name: "stream of a chat that ended", args: []string{"stream", "w1"}, exit: 3,
			wantArgv: []string{"stream", "w1"}, wantStdout: "line\n", wantStderr: "pfm chat stream: w1 is gone\n",
		},
		{
			name: "watch", args: []string{"watch", "w1", "--once"},
			wantArgv: []string{"watch", "--once", "--poll", "10", "w1"}, wantStdout: "line\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "crosschat")
			if err := testjail.WriteExecutableNeverRun(bin, []byte("#!/bin/sh\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv(chatrouter.EnvBin, bin)
			scripted := &deps.FakeRunner{}
			scripted.ScriptStartOutput([]string{bin}, deps.StartOutput{Stdout: "line\n", ExitCode: test.exit})
			fake := &chatrouter.FakeCrosschat{Answer: func(chatrouter.FakeCall) chatrouter.FakeAnswer {
				return chatrouter.FakeAnswer{JSON: map[string]any{"session_id": "s1"}}
			}}
			previous := commandRunner
			commandRunner = fake.Runner(bin, scripted)
			t.Cleanup(func() { commandRunner = previous })
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"chat"}, test.args...), &stdout, &stderr)
			var argv []string
			for _, start := range scripted.Starts() {
				argv = append(argv, start.Argv[1:]...)
			}
			if code != test.exit || stdout.String() != test.wantStdout || stderr.String() != test.wantStderr ||
				!slices.Equal(argv, test.wantArgv) {
				t.Fatalf("pfm chat %q = %d\nstdout %q\nstderr %q\nargv %q\nwant %d %q %q %q",
					test.args, code, stdout.String(), stderr.String(), argv,
					test.exit, test.wantStdout, test.wantStderr, test.wantArgv)
			}
		})
	}
}

// TestChatSaveWithoutATranscriptSavesTheCallingChat: crosschat's save names the calling chat itself, so pfm
// asks it nothing else first.
func TestChatSaveWithoutATranscriptSavesTheCallingChat(t *testing.T) {
	root := jailTest(t)
	target := filepath.Join(root, "saved.md")
	asked := serveCrosschat(t, func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		if call.Tool == "save" {
			if err := os.WriteFile(target, []byte("# Chat w1\n"), 0o600); err != nil {
				t.Errorf("write the saved file: %v", err)
			}
			return chatrouter.FakeAnswer{JSON: map[string]any{"address": "w1"}}
		}
		return chatrouter.FakeAnswer{Text: `[{"role":"user","text":"hi"},{"role":"assistant","text":"ok"}]`}
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"chat", "save", target}, &stdout, &stderr)
	want := []string{
		`read {"args":["w1"],"json":true,"tail":"1073741824"}`,
		`save {"args":["` + target + `"]}`,
	}
	if code != 0 || stderr.String() != "" || !slices.Equal(asked(), want) ||
		!strings.HasPrefix(stdout.String(), "Appended transcript (1 user records) + env snapshot -> "+target) {
		t.Fatalf(
			"save = %d\nstdout %q\nstderr %q\nasked %q\nwant %q",
			code,
			stdout.String(),
			stderr.String(),
			asked(),
			want,
		)
	}
}
