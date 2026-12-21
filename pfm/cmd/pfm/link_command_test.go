package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	pfmcall "github.com/rezzminator/professor/pfm/internal/call"
	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/link"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/resolve"
)

func TestChatLastAcrossALink(t *testing.T) {
	refused := deps.RunResult{
		ExitCode: 255,
		Stderr:   []byte("ssh: connect to host pi.lan port 22: Connection refused\n"),
	}
	rows := []struct {
		target      string
		remote      deps.RunResult
		wantCode    int
		wantStdout  string
		wantStderr  string
		wantCommand string
	}{
		{
			target:      "devbox:builder",
			remote:      deps.RunResult{Stdout: []byte(`{"protocol":1,"self":"devbox","stdout":"all green\n"}`)},
			wantStdout:  "all green\n",
			wantCommand: "devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'chat' 'last' 'builder'",
		},
		{
			target: "devbox:probe",
			remote: deps.RunResult{
				Stdout: []byte(
					`{"protocol":1,"self":"devbox","exit":3,"stderr":"pfm chat last: \"probe\" has not answered yet\n"}`,
				),
			},
			wantCode:    3,
			wantStderr:  "pfm chat last: \"probe\" has not answered yet\n",
			wantCommand: "devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'chat' 'last' 'probe'",
		},
		{
			target: "devbox:builder",
			remote: deps.RunResult{
				Stdout: []byte(`{"protocol":2,"self":"devbox","error":"caller runs link protocol 1, this machine 2"}`),
			},
			wantCode:    1,
			wantStderr:  "pfm chat last: devbox runs link protocol 2, this machine 1: update pfm here\n",
			wantCommand: "devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'chat' 'last' 'builder'",
		},
		{
			target:      "pi:builder",
			remote:      refused,
			wantCode:    1,
			wantStderr:  "pfm chat last: pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)\n",
			wantCommand: "pi.lan PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/usr/bin/pfm' 'internal' 'link' '--protocol' '1' 'chat' 'last' 'builder'",
		},
		{
			target: "mac:builder", wantCode: 4, wantStdout: "builder\tnot-found\n",
			wantStderr: "pfm chat: no chat named \"builder\"\n",
		},
		{target: "devbox:", wantCode: 2, wantStderr: "pfm chat last: devbox:: no chat after the link name\n"},
	}
	for _, row := range rows {
		jailTest(t)
		commands := useLinks(t, twoLinks, func(string, string) deps.RunResult { return row.remote })
		var stdout, stderr bytes.Buffer
		code := run([]string{"chat", "last", row.target}, &stdout, &stderr)
		wantCommands := []string{}
		if row.wantCommand != "" {
			wantCommands = []string{row.wantCommand}
		}
		if code != row.wantCode || stdout.String() != row.wantStdout || stderr.String() != row.wantStderr ||
			!reflect.DeepEqual(append([]string{}, *commands...), wantCommands) {
			t.Errorf("pfm chat last %s = %d, stdout %q, stderr %q, ssh %q; want %d, %q, %q, %q", row.target, code,
				stdout.String(), stderr.String(), *commands, row.wantCode, row.wantStdout, row.wantStderr, wantCommands)
		}
	}
}

const optLinks = `{"version":2,"self":"mac","links":{` +
	`"devbox":{"host":"devbox","pfm":"/opt/pfm/bin/pfm","self":"devbox","protocol":1,"version":"0.103.0"}}}`

func TestLinkVerbsReachTheMachineConfig(t *testing.T) {
	jailTest(t)
	useLinks(t, twoLinks, func(string, string) deps.RunResult { return deps.RunResult{} })
	var stdout, stderr bytes.Buffer
	if code := run([]string{"link", "self"}, &stdout, &stderr); code != 0 || stdout.String() != "mac\n" {
		t.Fatalf("pfm link self = %d, stdout %q, stderr %q; want 0 and mac", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"internal", "link", "--protocol", "1", "hello"}, &stdout, &stderr); code != 0 {
		t.Fatalf("pfm internal link hello = %d, stderr %q", code, stderr.String())
	}
	var got link.Response
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("pfm internal link hello stdout %q: %v", stdout.String(), err)
	}
	if want := (link.Response{Protocol: 1, Version: version, Self: "mac"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("pfm internal link hello = %#v, want %#v", got, want)
	}
}

func TestChatOpenAcrossALinkPrintsTheSSHAttachLine(t *testing.T) {
	jailTest(t)
	commands := useLinks(t, twoLinks, func(string, string) deps.RunResult { return deps.RunResult{} })
	dir, err := paths.TempDir("link")
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		target     string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			target: "devbox:builder",
			wantStdout: `'ssh' '-t' '-o' 'BatchMode=yes' '-o' 'ConnectTimeout=10' '-o' 'ServerAliveInterval=30' '-o' 'ControlMaster=auto' ` +
				`'-o' 'ControlPersist=60' '-o' 'ControlPath=` + filepath.Join(
				dir,
				"2ff8ddd6",
			) + `' '--' 'devbox' ` +
				`'PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" ` +
				`'"'"'/opt/pfm/bin/pfm'"'"' '"'"'chat'"'"' '"'"'open'"'"' '"'"'builder'"'"''` + "\n",
		},
		{
			target: "mac:builder", wantCode: 4, wantStdout: "builder\tnot-found\n",
			wantStderr: "pfm chat: no chat named \"builder\"\n",
		},
		{target: "devbox:", wantCode: 2, wantStderr: "pfm chat open: devbox:: no chat after the link name\n"},
	}
	for _, row := range rows {
		var stdout, stderr bytes.Buffer
		code := run([]string{"chat", "open", row.target}, &stdout, &stderr)
		if code != row.wantCode || stdout.String() != row.wantStdout || stderr.String() != row.wantStderr {
			t.Errorf("pfm chat open %s = %d, stdout %q, stderr %q; want %d, %q, %q", row.target, code,
				stdout.String(), stderr.String(), row.wantCode, row.wantStdout, row.wantStderr)
		}
	}
	if len(*commands) != 0 {
		t.Errorf("open ran ssh %q, want none: the attach line is the shell's to run", *commands)
	}
}

func TestChatCallAcrossALinkNamesThisMachineAsSender(t *testing.T) {
	jailTest(t)
	commands := useLinks(t, twoLinks, func(string, string) deps.RunResult {
		return deps.RunResult{Stdout: []byte(`{"protocol":1,"self":"devbox"}`)}
	})
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	prefix := "devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' '--from-machine' 'mac' "
	rows := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"a process with no chat identity", context.Background(), prefix + "'chat' 'call' 'builder' 'hi'"},
		{
			"an MCP request's caller",
			pfmchat.PinCaller(context.Background(), resolve.Identity{Session: "cc-a", ID: "019ffd1e"}, " planner "),
			prefix + "'--from-label' 'planner' '--from-sid' '019ffd1e' 'chat' 'call' 'builder' 'hi'",
		},
	}
	for _, row := range rows {
		*commands = (*commands)[:0]
		var stdout, stderr bytes.Buffer
		if code, handled, _ := runChatVerbAcrossLink(
			row.ctx, "call", []string{"devbox:builder", "hi"}, &stdout, &stderr, runtime,
		); !handled || code != 0 {
			t.Fatalf("%s: runChatVerbAcrossLink = %d, %v, stderr %q", row.name, code, handled, stderr.String())
		}
		if len(*commands) != 1 || (*commands)[0] != row.want {
			t.Errorf("%s: ssh = %q, want [%q]", row.name, *commands, row.want)
		}
	}
}

func TestReceivedMessageSignsWithThisMachinesLinkName(t *testing.T) {
	jailTest(t)
	useLinks(t, twoLinks, func(string, string) deps.RunResult { return deps.RunResult{} })
	runtime, err := pfmconfig.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	engine, err := pfmchat.NewCallEngine(true, &runtime)
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		machine string
		want    pfmcall.Sender
	}{
		{"devbox", pfmcall.Sender{Label: "builder", UUID: "019ffd1e", Machine: "devbox", Link: "devbox"}},
		{"laptop", pfmcall.Sender{Label: "builder", UUID: "019ffd1e", Machine: "laptop"}},
	}
	for _, row := range rows {
		ctx := link.WithOrigin(
			context.Background(),
			link.Origin{Machine: row.machine, Label: "builder", ID: "019ffd1e"},
		)
		if got := engine.OutgoingSender(callContext(ctx, []commandRuntime{runtime})); got != row.want {
			t.Errorf("sender from %s = %+v, want %+v", row.machine, got, row.want)
		}
	}
}
