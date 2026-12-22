package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// selfHost is the machine column a local row shows with no self name configured: the host name up
// to its first dot.
func selfHost(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname: %v", err)
	}
	host, _, _ = strings.Cut(host, ".")
	return host
}

// useLinks points the run at a machine file holding body and answers every ssh exec through
// answer, the one runner seam the link transport takes; it returns the remote commands ssh ran.
func useLinks(t *testing.T, body string, answer func(host, command string) deps.RunResult) *[]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), pfmconfig.FileName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(paths.EnvConfig, path)
	commands := &[]string{}
	var recording sync.Mutex // links are asked side by side
	fake := &deps.FakeRunner{}
	fake.Handle([]string{"ssh"}, func(_ context.Context, call deps.RunCall) (deps.RunResult, error) {
		host, command := call.Argv[len(call.Argv)-2], call.Argv[len(call.Argv)-1]
		recording.Lock()
		*commands = append(*commands, host+" "+command)
		recording.Unlock()
		return answer(host, command), nil
	})
	previous := commandRunner
	commandRunner = fake
	t.Cleanup(func() { commandRunner = previous })
	return commands
}

const twoLinks = `{"version":2,"self":"mac","links":{` +
	`"devbox":{"host":"devbox","pfm":"/opt/pfm/bin/pfm","self":"devbox","protocol":1,"version":"0.103.0"},` +
	`"pi":{"host":"pi.lan","pfm":"/usr/bin/pfm","self":"pi","protocol":1,"version":"0.103.0"}}}`

func devboxUpPiDown(host, _ string) deps.RunResult {
	if host == "pi.lan" {
		return deps.RunResult{
			ExitCode: 255,
			Stderr:   []byte("ssh: connect to host pi.lan port 22: Connection refused\n"),
		}
	}
	return deps.RunResult{Stdout: []byte(`{"protocol":1,"version":"0.103.0","self":"devbox","chats":[` +
		`{"name":"builder","session":"builder","state":"idle","presence":"w1:p2 .professor idle","dir":"~/.professor","lastPrompt":"ship it"}]}`)}
}

func TestChatLSAddsEachLinksChats(t *testing.T) {
	jailTest(t)
	testwait.ProcessClock(t, clock.NewFake(time.Unix(1_800_000_000, 0)))
	commands := useLinks(t, twoLinks, devboxUpPiDown)
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{}}}
	})
	repo := filepath.Join(t.TempDir(), ".professor")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	row := "  devbox builder                      builder                  idle    w1:p2 .professor idle  "
	failure := "pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)\n"
	for _, test := range []struct {
		args         []string
		wantStdout   string
		wantCommands []string
	}{
		{
			args:       []string{"chat", "ls"},
			wantStdout: "live chats in this repo (machine · name · session · state · herdr · last activity):\n" + row + "ship it\n" + failure,
			wantCommands: []string{
				"devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--repo' '.professor'",
				"pi.lan PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/usr/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--repo' '.professor'",
			},
		},
		{
			args: []string{"chat", "ls", "--json"},
			wantStdout: `{"chats":[{"machine":"devbox","name":"builder","session":"builder","state":"idle",` +
				`"presence":"w1:p2 .professor idle","dir":"~/.professor","lastPrompt":"ship it"}],` +
				`"failures":[{"machine":"pi","error":"pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)"}]}` +
				"\n",
			wantCommands: []string{
				"devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--repo' '.professor'",
				"pi.lan PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/usr/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--repo' '.professor'",
			},
		},
		{
			args:       []string{"chat", "ls", "--all"},
			wantStdout: "live chats everywhere (machine · name · session · state · herdr · dir · last activity):\n" + row + "~/.professor  ship it\n" + failure,
			wantCommands: []string{
				"devbox PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/opt/pfm/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--all'",
				"pi.lan PATH=\"$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin:$PATH\" '/usr/bin/pfm' 'internal' 'link' '--protocol' '1' 'ls' '--all'",
			},
		},
	} {
		*commands = nil
		var stdout, stderr bytes.Buffer
		code := run(test.args, &stdout, &stderr)
		got := append([]string(nil), *commands...)
		if len(got) == 2 && got[0] > got[1] {
			got[0], got[1] = got[1], got[0]
		}
		if code != 1 || stdout.String() != test.wantStdout ||
			strings.Join(got, "\n") != strings.Join(test.wantCommands, "\n") {
			t.Errorf("pfm %q = %d\nstdout %q\nstderr %q\nssh %q\nwant 1\nstdout %q\nssh %q",
				test.args, code, stdout.String(), stderr.String(), got, test.wantStdout, test.wantCommands)
		}
	}

	// A chat with no name is listed to a program with its address and an empty name, never a stand-in.
	useLinks(t, twoLinks, func(host, command string) deps.RunResult {
		if host == "pi.lan" {
			return devboxUpPiDown(host, command)
		}
		return deps.RunResult{Stdout: []byte(`{"protocol":1,"version":"0.103.0","self":"devbox","chats":[` +
			`{"address":"019f0000-0000-7000-8000-00000000000a","name":"(unnamed)","session":"cc-1","state":"idle","nameless":true},` +
			`{"address":"019f0000-0000-7000-8000-00000000000b","name":"fix the build","session":"cc-2","state":"idle","lastPrompt":"fix the build","nameless":true}]}`)}
	})
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{JSON: map[string]any{"chats": []any{}}}
	})
	var stdout, stderr bytes.Buffer
	code := run([]string{"chat", "ls", "--all", "--json"}, &stdout, &stderr)
	want := `{"chats":[{"machine":"devbox","name":"","session":"cc-1","state":"idle","address":"devbox:019f0000-0000-7000-8000-00000000000a"},` +
		`{"machine":"devbox","name":"","session":"cc-2","state":"idle","lastPrompt":"fix the build","address":"devbox:019f0000-0000-7000-8000-00000000000b"}],` +
		`"failures":[{"machine":"pi","error":"pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)"}]}` + "\n"
	if code != 1 || stdout.String() != want {
		t.Errorf(
			"nameless listing = %d\nstdout %q\nstderr %q\nwant 1\nstdout %q",
			code,
			stdout.String(),
			stderr.String(),
			want,
		)
	}
}

// lineSignal is a stdout that closes seen once it holds lines lines.
type lineSignal struct {
	mu    sync.Mutex
	text  strings.Builder
	lines int
	seen  chan struct{}
	once  sync.Once
}

func (out *lineSignal) Write(data []byte) (int, error) {
	out.mu.Lock()
	defer out.mu.Unlock()
	out.text.Write(data)
	if strings.Count(out.text.String(), "\n") >= out.lines {
		out.release()
	}
	return len(data), nil
}

func (out *lineSignal) release() { out.once.Do(func() { close(out.seen) }) }

func (out *lineSignal) String() string {
	out.mu.Lock()
	defer out.mu.Unlock()
	return out.text.String()
}

// This machine's rows are printed while every link is still to answer, in the machine column the slowest
// link's name sets.
func TestChatLSPrintsLocalRowsBeforeAnyLinkAnswers(t *testing.T) {
	jailTest(t)
	testwait.ProcessClock(t, clock.NewFake(time.Unix(1_800_000_000, 0)))
	// The row's presence reads "—" on a machine with no Herdr, which this one plays whatever it has installed.
	t.Setenv("PATH", t.TempDir())
	t.Setenv(herdr.EnvBin, "")
	local := "  mac    here                                                  idle    —    \n"
	first := "live chats everywhere (machine · name · session · state · herdr · dir · last activity):\n" + local
	stdout := &lineSignal{lines: 2, seen: make(chan struct{})}
	links := make(chan struct{})
	useLinks(t, twoLinks, func(host, command string) deps.RunResult {
		<-links
		return devboxUpPiDown(host, command)
	})
	serveCrosschat(t, func(chatrouter.FakeCall) chatrouter.FakeAnswer {
		return chatrouter.FakeAnswer{
			JSON: map[string]any{"chats": []any{map[string]any{"name": "here", "state": "idle"}}},
		}
	})
	code := make(chan int, 1)
	var stderr bytes.Buffer
	go func() {
		code <- run([]string{"chat", "ls", "--all"}, stdout, &stderr)
		stdout.release() // an early end prints no further line
	}()
	testwait.Receive(t, "the local row printed while the links are held", stdout.seen)
	if printed := stdout.String(); printed != first {
		close(links)
		t.Fatalf("stdout while the links are held %q, stderr %q; want %q", printed, stderr.String(), first)
	}
	close(links)
	got, _ := testwait.Receive(t, "chat ls ended", code)
	want := first +
		"  devbox builder                      builder                  idle    w1:p2 .professor idle  ~/.professor  ship it\n" +
		"pi: unreachable (ssh: connect to host pi.lan port 22: Connection refused)\n"
	if got != 1 || stdout.String() != want {
		t.Fatalf(
			"chat ls --all = %d\nstdout %q\nstderr %q\nwant 1\nstdout %q",
			got,
			stdout.String(),
			stderr.String(),
			want,
		)
	}
}
