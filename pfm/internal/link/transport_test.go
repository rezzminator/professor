package link

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

var devbox = config.Link{Host: "devbox", PFM: "/opt/pfm/bin/pfm", Self: "devbox", Protocol: 1}

func TestCallRunsOneSSHExec(t *testing.T) {
	client, runner := fakeSSH(
		answerJSON(
			"rc noise\n" + `{"protocol":1,"version":"0.103.0-alpha","self":"devbox","exit":3,"stdout":"answer\n"}`,
		),
	)
	got, err := client.Chat(context.Background(), "devbox", devbox, "last", "it's me")
	if err != nil {
		t.Fatalf("Chat err = %v", err)
	}
	want := Response{Protocol: 1, Version: "0.103.0-alpha", Self: "devbox", Exit: 3, Stdout: "answer\n"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Chat = %#v, want %#v", got, want)
	}
	wantArgv := []string{
		"ssh",
		"-o",
		"BatchMode=yes",
		"-o",
		"ConnectTimeout=10",
		"-o",
		"ServerAliveInterval=30",
		"-o",
		"ControlMaster=auto",
		"-o",
		"ControlPersist=60",
		"-o",
		"ControlPath=/ctl/2ff8ddd6",
		"--",
		"devbox",
		`PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'chat' 'last' 'it'"'"'s me'`,
	}
	calls := runner.Calls()
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, wantArgv) {
		t.Fatalf("ssh calls = %#v, want one %#v", calls, wantArgv)
	}
}

func TestChatFromCarriesTheSenderBeforeTheVerb(t *testing.T) {
	client, runner := fakeSSH(answerJSON(`{"protocol":1}`))
	origin := Origin{Machine: "mac", Label: "fix: tests", ID: "019ffd1e"}
	if _, err := client.ChatFrom(context.Background(), "devbox", devbox, origin, "call", "builder", "hi"); err != nil {
		t.Fatalf("ChatFrom err = %v", err)
	}
	want := `PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' '--from-machine' 'mac' ` +
		`'--from-label' 'fix: tests' '--from-sid' '019ffd1e' 'chat' 'call' 'builder' 'hi'`
	calls := runner.Calls()
	if len(calls) != 1 || calls[0].Argv[len(calls[0].Argv)-1] != want {
		t.Fatalf("ssh calls = %#v, want one ending %q", calls, want)
	}
}

func TestAttachLineIsTheTransportWithATerminal(t *testing.T) {
	client, _ := fakeSSH(answerJSON(`{"protocol":1}`))
	got, err := client.AttachLine(devbox, "open", "builder")
	if err != nil {
		t.Fatalf("AttachLine err = %v", err)
	}
	want := `'ssh' '-t' '-o' 'BatchMode=yes' '-o' 'ConnectTimeout=10' '-o' 'ServerAliveInterval=30' '-o' 'ControlMaster=auto' ` +
		`'-o' 'ControlPersist=60' '-o' 'ControlPath=/ctl/2ff8ddd6' '--' 'devbox' ` +
		`'PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH" ` +
		`'"'"'/opt/pfm/bin/pfm'"'"' '"'"'chat'"'"' '"'"'open'"'"' '"'"'builder'"'"''`
	if got != want {
		t.Fatalf("AttachLine = %s, want %s", got, want)
	}
}

func TestCallClassifiesFailures(t *testing.T) {
	rows := []struct {
		name   string
		ctx    context.Context
		result deps.RunResult
		runErr error
		want   string
	}{
		{
			name: "refused",
			result: deps.RunResult{
				ExitCode: 255,
				Stderr:   []byte("ssh: connect to host devbox port 22: Connection refused\n"),
			},
			want: "devbox: unreachable (ssh: connect to host devbox port 22: Connection refused)",
		},
		{
			name:   "auth",
			result: deps.RunResult{ExitCode: 255, Stderr: []byte("op@devbox: Permission denied (publickey).\n")},
			want:   "devbox: auth failed (op@devbox: Permission denied (publickey).)",
		},
		{
			name: "deadline", ctx: testwait.Expired(), result: deps.RunResult{ExitCode: -1},
			want: "devbox: timed out (no answer before the deadline)",
		},
		{
			name: "no ssh", runErr: errors.New(`exec: "ssh": executable file not found in $PATH`),
			want: `devbox: failed (run ssh: exec: "ssh": executable file not found in $PATH)`,
		},
		{
			name: "newer remote",
			result: deps.RunResult{
				Stdout: []byte(`{"protocol":2,"self":"devbox","error":"caller runs link protocol 1, this machine 2"}`),
			},
			want: "devbox runs link protocol 2, this machine 1: update pfm here",
		},
		{
			name: "pfm without links",
			result: deps.RunResult{
				ExitCode: 1,
				Stderr: []byte("pfm internal: unknown subcommand \"link\" — registered by a " +
					"different pfm version than this binary (0.103.0-alpha); run `pfm install --yes` with the binary you intend to keep\n"),
			},
			want: "devbox runs no link protocol, this machine 1: update pfm on devbox",
		},
		{
			name:   "pfm without links refusing by usage",
			result: deps.RunResult{ExitCode: 2, Stderr: []byte("usage: pfm internal <command>\n")},
			want:   "devbox runs no link protocol, this machine 1: update pfm on devbox",
		},
		{
			name:   "remote refusal",
			result: deps.RunResult{Stdout: []byte(`{"protocol":1,"error":"unknown link verb \"x\""}`)},
			want:   `devbox: failed (unknown link verb "x")`,
		},
		{
			name:   "missing pfm",
			result: deps.RunResult{ExitCode: 127, Stderr: []byte("sh: /opt/pfm/bin/pfm: not found\n")},
			want:   "devbox: failed (sh: /opt/pfm/bin/pfm: not found)",
		},
		{
			name: "silent exit", result: deps.RunResult{ExitCode: 1},
			want: "devbox: failed (remote pfm exited 1 with no link answer)",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			client, _ := fakeSSH(func(string, string) (deps.RunResult, error) { return row.result, row.runErr })
			ctx := row.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			_, err := client.Call(ctx, "devbox", devbox, VerbHello)
			var linkErr *Error
			if !errors.As(err, &linkErr) || err.Error() != row.want {
				t.Fatalf("Call err = %v, want *Error %q", err, row.want)
			}
		})
	}
}

func TestCallRefusesWithoutControlDir(t *testing.T) {
	client, runner := fakeSSH(answerJSON(`{"protocol":1}`))
	client.ControlDir = func() (string, error) { return "", errors.New("mkdir: read-only") }
	_, err := client.Call(context.Background(), "devbox", devbox, VerbHello)
	if want := "devbox: failed (control socket directory: mkdir: read-only)"; err == nil || err.Error() != want ||
		len(runner.Calls()) != 0 {
		t.Fatalf("Call err = %v with %d ssh calls, want %q and none", err, len(runner.Calls()), want)
	}
}
