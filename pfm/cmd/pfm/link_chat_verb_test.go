package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/link"
)

func TestChatVerbsAcrossALink(t *testing.T) {
	const devbox = "devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' "
	answer := func(exit int, stdout, stderr string) deps.RunResult {
		body, err := json.Marshal(
			link.Response{Protocol: 1, Self: "devbox", Exit: exit, Stdout: stdout, Stderr: stderr},
		)
		if err != nil {
			t.Fatal(err)
		}
		return deps.RunResult{Stdout: body}
	}
	rows := []struct {
		args       []string
		remote     deps.RunResult
		wantCode   int
		wantStdout string
		wantStderr string
		wantRemote string
		homeDir    string // working directory, relative to the jailed home, the row runs in
	}{
		{
			args:       []string{"new", "hello", "--name", "devbox:probe"},
			homeDir:    "work/.professor",
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'new' '--cwd' '~/work/.professor' 'hello' '--name' 'probe'",
		},
		{
			args:       []string{"new", "hello", "--name", "devbox:probe", "--cwd", "/srv/x"},
			homeDir:    "work/.professor",
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'new' 'hello' '--name' 'probe' '--cwd' '/srv/x'",
		},
		{
			args:       []string{"new", "hello", "--name", "devbox:probe"},
			homeDir:    ".",
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'new' 'hello' '--name' 'probe'",
		},
		{
			args:       []string{"status", "devbox:builder"},
			homeDir:    "work",
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'status' 'builder'",
		},
		{
			args:       []string{"capture", "devbox:019f0000-0000-7000-8000-00000000000a"},
			remote:     answer(0, "screen\n", ""),
			wantStdout: "screen\n",
			wantRemote: "'chat' 'capture' '019f0000-0000-7000-8000-00000000000a'",
		},
		{
			args:       []string{"status", "--json", "devbox:builder"},
			remote:     answer(3, "{\"name\":\"builder\",\"state\":\"dead\"}\n", ""),
			wantCode:   3,
			wantStdout: "{\"name\":\"builder\",\"state\":\"dead\"}\n",
			wantRemote: "'chat' 'status' '--json' 'builder'",
		},
		{
			args:       []string{"status", "--engine", "claude", "--summary", "devbox:builder"},
			remote:     answer(0, "working\n", ""),
			wantStdout: "working\n",
			wantRemote: "'chat' 'status' '--engine' 'claude' '--summary' 'builder'",
		},
		{
			args:       []string{"read", "--tail", "3", "devbox:builder"},
			remote:     answer(0, "A: done\n", ""),
			wantStdout: "A: done\n",
			wantRemote: "'chat' 'read' '--tail' '3' 'builder'",
		},
		{
			args:       []string{"read", "devbox:ghost"},
			remote:     answer(4, "", "pfm chat: no such chat \"ghost\"\n"),
			wantCode:   4,
			wantStderr: "pfm chat: no such chat \"ghost\"\n",
			wantRemote: "'chat' 'read' 'ghost'",
		},
		{
			args:       []string{"call", "--force-now", "devbox:builder", "hello", "there"},
			remote:     answer(6, "", "pfm chat call: not delivered\n"),
			wantCode:   6,
			wantStderr: "pfm chat call: not delivered\n",
			wantRemote: "'--from-machine' 'mac' 'chat' 'call' '--force-now' 'builder' 'hello' 'there'",
		},
		{
			args:       []string{"call", "--then", "next", "devbox:builder", "hi"},
			remote:     answer(0, "delivered\n", ""),
			wantStdout: "delivered\n",
			wantRemote: "'--from-machine' 'mac' 'chat' 'call' '--then' 'next' 'builder' 'hi'",
		},
		{
			args:       []string{"ask", "--timeout", "0", "devbox:builder", "say", "ok"},
			remote:     answer(5, "", "pfm chat ask: no answer within 0s\n"),
			wantCode:   5,
			wantStderr: "pfm chat ask: no answer within 0s\n",
			wantRemote: "'--from-machine' 'mac' 'chat' 'ask' '--timeout' '0' 'builder' 'say' 'ok'",
		},
		{
			args:       []string{"ask", "--", "devbox:builder", "-dash"},
			remote:     answer(0, "ok\n", ""),
			wantStdout: "ok\n",
			wantRemote: "'--from-machine' 'mac' 'chat' 'ask' '--' 'builder' '-dash'",
		},
		{
			args:       []string{"ask", "devbox:builder", "--now"},
			remote:     answer(0, "ok\n", ""),
			wantStdout: "ok\n",
			wantRemote: "'--from-machine' 'mac' 'chat' 'ask' 'builder' '--now'",
		},
		{
			args:       []string{"new", "devbox:probe", "--cwd", "/srv/x"},
			remote:     answer(0, "started probe\n", ""),
			wantStdout: "started probe\n",
			wantRemote: "'chat' 'new' 'probe' '--cwd' '/srv/x'",
		},
		{
			args:       []string{"new", "--cwd", "/srv/x", "--name", "devbox:probe", "--await"},
			remote:     answer(0, "hi\n", ""),
			wantStdout: "hi\n",
			wantRemote: "'chat' 'new' '--cwd' '/srv/x' '--name' 'probe' '--await'",
		},
		{
			args:       []string{"new", "hello", "--name", "devbox:probe"},
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'new' 'hello' '--name' 'probe'",
		},
		{
			args:     []string{"call", "devbox:builder", "--file", "notes.md"},
			wantCode: 2,
			wantStderr: "pfm chat call: --file names a file on this machine and does not cross a link; " +
				"pass the message text\n",
		},
		{
			args:       []string{"new", "--name=devbox:probe"},
			remote:     answer(0, "", ""),
			wantRemote: "'chat' 'new' '--name=probe'",
		},
		{
			args:       []string{"kill", "devbox:probe", "--exit"},
			remote:     answer(0, "killed probe\n", ""),
			wantStdout: "killed probe\n",
			wantRemote: "'chat' 'kill' 'probe' '--exit'",
		},
		{
			args: []string{"status", "mac:builder"}, wantCode: 4, wantStdout: "builder\tnot-found\n",
			wantStderr: "pfm chat: no chat named \"builder\"\n",
		},
		{
			args: []string{"call", "--to", "mac:builder", "hi"}, wantCode: 4,
			wantStderr: "pfm chat: no chat named \"builder\"\n",
		},
		{
			args: []string{"status", "COSMOS:builder"}, wantCode: 4, wantStdout: "COSMOS:builder\tnot-found\n",
			wantStderr: "pfm chat: no chat named \"COSMOS:builder\"\n",
		},
		{
			args:       []string{"kill", "devbox:"},
			wantCode:   2,
			wantStderr: "pfm chat kill: devbox:: no chat after the link name\n",
		},
	}
	for _, row := range rows {
		jailTest(t)
		if row.homeDir != "" {
			home, err := os.UserHomeDir()
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(home, row.homeDir)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Chdir(dir)
		}
		commands := useLinks(t, optLinks, func(string, string) deps.RunResult { return row.remote })
		serveCrosschat(t, emptyCrosschat)
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"chat"}, row.args...), &stdout, &stderr)
		wantCommands := []string{}
		if row.wantRemote != "" {
			wantCommands = []string{devbox + row.wantRemote}
		}
		if code != row.wantCode || stdout.String() != row.wantStdout || stderr.String() != row.wantStderr ||
			!reflect.DeepEqual(append([]string{}, *commands...), wantCommands) {
			t.Errorf("pfm chat %q = %d, stdout %q, stderr %q, ssh %q; want %d, %q, %q, %q", row.args, code,
				stdout.String(), stderr.String(), *commands, row.wantCode, row.wantStdout, row.wantStderr, wantCommands)
		}
	}
}
