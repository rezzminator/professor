package hookentry

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Every Claude Code command that is no chat in this terminal becomes the real Claude with the words as typed, and
// crosschat hears nothing; a chat, its prompt a command's name with more to say included, stays crosschat's.
func TestEveryClaudeCommandButAChatRunsAsClaudesOwn(t *testing.T) {
	idleProcessClock(t)
	newer := deps.RunResult{Stdout: []byte("Usage: claude [options] [command] [prompt]\n\n" +
		"Options:\n  hello    no command\n\nCommands:\n  mcp                 Configure MCP servers\n" +
		"  tidy|tidy-up <id>   Tidies what\n                      hello and more\n")}
	for _, test := range []struct {
		words  string // blank-separated, "_" a blank inside one word
		help   deps.RunResult
		chat   bool
		helped int
		stderr string
	}{
		{words: "--bg --model haiku fix_it"},
		{words: "--background fix"},
		{words: "attach 1f"},
		{words: "logs 1f"},
		{words: "stop 1f"},
		{words: "kill 1f"},
		{words: "rm 1f"},
		{words: "respawn --all"},
		{words: "daemon run --origin transient"},
		{words: "auth login"},
		{words: "auto-mode reset"},
		{words: "gateway --port 1"},
		{words: "import codex"},
		{words: "purge /work"},
		{words: "ultrareview 12"},
		{words: "upgrade"},
		{words: "plugins list"},
		{words: "accept-program /bin/git"},
		{words: "--bg-spare /tmp/claim.sock"},
		{words: "--bg-pty-host /tmp/pty.sock 80 24 -- claude"},
		{words: "--daemon-worker"},
		{words: "--claude-in-chrome-mcp"},
		{words: "-p stop"},
		{words: "--model opus agents"},
		{words: "tidy 1f", help: newer, helped: 1},
		{words: "tidy-up", help: newer, helped: 1},
		{words: "", chat: true},
		{words: "stop_the_server", chat: true},
		{words: "attach_the_file now", chat: true},
		{words: "--resume stop", chat: true},
		{words: "--continue", chat: true},
		{words: "--name logs fix_it", chat: true},
		{words: "--model opus --permission-mode plan", chat: true},
		{words: "Hello", chat: true},
		{words: "hello", help: newer, chat: true, helped: 1},
		{
			words: "hello", help: deps.RunResult{ExitCode: 3}, chat: true, helped: 1,
			stderr: "pfm internal launch: cannot tell whether \"hello\" is a Claude Code command (/opt/claude --help: " +
				"exit code 3); starting it as a chat's prompt\n",
		},
		{
			words: "hello", help: deps.RunResult{Stdout: []byte("Usage: claude\n")}, chat: true, helped: 1,
			stderr: "pfm internal launch: cannot tell whether \"hello\" is a Claude Code command (/opt/claude --help: " +
				"it lists no commands); starting it as a chat's prompt\n",
		},
	} {
		t.Run(test.words, func(t *testing.T) {
			rig := typeIn(t, nil)
			if test.help.Stdout != nil || test.help.ExitCode != 0 {
				rig.help = test.help
			}
			words := strings.Fields(test.words)
			for index := range words {
				words[index] = strings.ReplaceAll(words[index], "_", " ")
			}
			if code := rig.claude(words...); code != 0 || rig.stderr.String() != test.stderr || rig.stdout.Len() != 0 {
				t.Fatalf("claude %q = %d, printed %q, told %q; want 0, nothing and %q",
					words, code, rig.stdout.String(), rig.stderr.String(), test.stderr)
			}
			if rig.helped != test.helped {
				t.Errorf("Claude Code was asked for its commands %d times, want %d", rig.helped, test.helped)
			}
			if test.chat {
				if len(rig.ran) < 2 || rig.ran[0] != rig.crosschat || rig.ran[1] != "new" {
					t.Fatalf("a chat became %q, want crosschat new", rig.line(rig.ran))
				}
				return
			}
			want := append([]string{"/opt/claude"}, words...)
			if calls := rig.fake.Calls(); !slices.Equal(rig.ran, want) || len(calls) != 0 {
				t.Fatalf("claude %q became %q, crosschat asked %+v; want %q and nothing",
					words, rig.line(rig.ran), calls, want)
			}
		})
	}
}

// A Claude Code that never answers what its commands are holds a chat up for the limit alone.
func TestAHungHelpStillStartsTheChat(t *testing.T) {
	fake := clock.NewFake(time.Unix(0, 0))
	testwait.ProcessClock(t, fake)
	rig := typeIn(t, nil)
	host := &deps.FakeRunner{}
	host.Handle([]string{"/opt/claude", "--help"}, func(ctx context.Context, _ deps.RunCall) (deps.RunResult, error) {
		fake.Advance(launchHelpLimit - 1)
		if err := ctx.Err(); err != nil {
			t.Errorf("the help is cut off before its limit: %v", err)
		}
		fake.Advance(1)
		return deps.RunResult{ExitCode: -1}, ctx.Err()
	})
	rig.runner = rig.fake.Runner(rig.crosschat, host)
	const told = "pfm internal launch: cannot tell whether \"hello\" is a Claude Code command (/opt/claude --help: " +
		"context deadline exceeded); starting it as a chat's prompt\n"
	if code := rig.claude("hello"); code != 0 || rig.stderr.String() != told || len(rig.ran) == 0 ||
		rig.ran[0] != rig.crosschat {
		t.Fatalf("claude hello = %d, told %q, became %q; want a chat and %q",
			code, rig.stderr.String(), rig.line(rig.ran), told)
	}
}

// A background agent is a session with no chat in this terminal: it gets what a print run gets, no more, no less.
func TestABackgroundAgentGetsWhatAPrintRunGets(t *testing.T) {
	var environs [][]string
	for _, flag := range []string{"-p", "--bg"} {
		rig := typeIn(t, nil)
		rig.runtime.Config.Claude.Settings = map[string]any{
			"env": map[string]any{"ANTHROPIC_SMALL_FAST_MODEL": "small"},
		}
		if code := rig.claude(flag, "hi"); code != 0 || !slices.Equal(rig.ran, []string{"/opt/claude", flag, "hi"}) {
			t.Fatalf("claude %s hi = %d %q, became %q", flag, code, rig.stderr.String(), rig.ran)
		}
		if countEnvironmentEntry(rig.environ, "ANTHROPIC_SMALL_FAST_MODEL=small") != 1 {
			t.Errorf("claude %s runs without the machine's session values", flag)
		}
		names := make([]string, 0, len(rig.environ))
		for _, entry := range rig.environ {
			name, _, _ := strings.Cut(entry, "=")
			names = append(names, name)
		}
		slices.Sort(names)
		environs = append(environs, names)
	}
	if !slices.Equal(environs[0], environs[1]) {
		t.Errorf("--bg runs with the variables\n%q\n-p with\n%q", environs[1], environs[0])
	}
}
