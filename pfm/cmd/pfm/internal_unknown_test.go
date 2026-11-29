package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/retired"
)

// TestRunInternalUnknownSubcommandIsANonBlockingHookError pins the exit code a
// hook sees when a different pfm version registered it: 1, never 2. Exit 2 is
// Claude Code's BLOCKING hook code — after a rolled-back update left a newer
// version's UserPromptSubmit hook behind, the older binary's usage exit erased
// every prompt ("UserPromptSubmit operation blocked by hook").
func TestRunInternalUnknownSubcommandIsANonBlockingHookError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runInternal([]string{"hook-from-a-newer-pfm"}, &stdout, &stderr, commandRuntime{}); code != 1 {
		t.Fatalf("unknown internal subcommand exit = %d, want 1 (non-blocking); stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `unknown subcommand "hook-from-a-newer-pfm"`) ||
		!strings.Contains(stderr.String(), "pfm install --yes") {
		t.Fatalf("stderr does not name the unknown subcommand and the fix: %q", stderr.String())
	}
	stderr.Reset()
	if code := runInternal(
		nil,
		&stdout,
		&stderr,
		commandRuntime{},
	); code != 2 ||
		!strings.Contains(stderr.String(), "usage: pfm internal") {
		t.Fatalf("bare `pfm internal` = %d, stderr=%q; want the usage and 2", code, stderr.String())
	}
}

// TestRunInternalRetiredHookRunsItsSuccessorOrNothing pins what a Claude
// session started before an install sees when it runs a hook that install
// retired: Claude Code keeps the hooks it read at start, so a stripped hook
// still fires on every prompt until the session restarts. A removed hook must
// exit 0 and print nothing — a UserPromptSubmit hook's stdout becomes prompt
// context, and its stderr is a warning on every prompt that no install can
// clear. A renamed hook runs its successor, so a chat launched before the
// rename still has its typed /pfm:space refused with the usage line instead of
// the prompt reaching the model; a successor this binary lacks leaves the
// retired answer as it was. A name the lists do not retire is unknown, and
// lists that cannot be read say so on that answer.
func TestRunInternalRetiredHookRunsItsSuccessorOrNothing(t *testing.T) {
	const lists = `{"hookCommands":[{"name":"sketch-nudge","subcommand":"internal sketch-nudge"},` +
		`{"name":"reload-intercept","subcommand":"internal reload-intercept"}]}`
	unknown := func(name string) string {
		return "pfm internal: unknown subcommand \"" + name + "\" — registered by a different pfm version than this " +
			"binary (dev); run `pfm install --yes` with the binary you intend to keep\n"
	}
	const spaceRefused = `{"decision":"block","reason":"` +
		`\u001b[31m\u001b[1m✗ Space failed — this /pfm:space did not move the chat\u001b[0m\n` +
		`\u001b[31m  You typed: /pfm:space a b\u001b[0m\n` +
		`\u001b[31m  What went wrong:\u001b[0m\n` +
		`\u001b[31m    usage: pfm chat space [name]\u001b[0m",` +
		`"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}` + "\n"
	// No seat to identify, so the refusal starts no clear of a real input box.
	for _, name := range []string{"TMUX", "TMUX_PANE", "HERDR_SOCKET_PATH", "HERDR_PANE_ID"} {
		t.Setenv(name, "")
	}
	for _, testCase := range []struct {
		name, lists, subcommand, stdin, stdout, stderr string
		renames                                        map[string]string
		code                                           int
	}{
		{name: "retired", lists: lists, subcommand: "sketch-nudge"},
		{
			name: "renamed runs its successor", lists: lists, subcommand: "reload-intercept",
			stdin: `{"prompt":"/pfm:space a b"}`, stdout: spaceRefused,
		},
		{
			name: "renamed to a subcommand this binary lacks", lists: lists, subcommand: "sketch-nudge",
			renames: map[string]string{"sketch-nudge": "sketch-paint"},
		},
		{name: "not retired", lists: lists, subcommand: "doodle-nudge", code: 1, stderr: unknown("doodle-nudge")},
		{
			name: "unreadable lists", lists: `{"hookCommands":`, subcommand: "sketch-nudge", code: 1,
			stderr: unknown("sketch-nudge") + "pfm internal: retired hooks unread: retired lists " +
				"{root}/002/templates/global/retired.json: decode: unexpected EOF\n",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.renames != nil {
				original := retired.RenamedInternalHooks
				retired.RenamedInternalHooks = testCase.renames
				t.Cleanup(func() { retired.RenamedInternalHooks = original })
			}
			if testCase.stdin != "" {
				stageStdin(t, testCase.stdin)
			}
			home := t.TempDir()
			stageRetiredClone(t, home, testCase.lists)
			var stdout, stderr bytes.Buffer
			runtime := commandRuntime{Paths: paths.Values{Home: home}}
			code := runInternal([]string{testCase.subcommand}, &stdout, &stderr, runtime)
			if got := rooted(stderr.String(), filepath.Dir(home)); code != testCase.code ||
				stdout.String() != testCase.stdout || got != testCase.stderr {
				t.Fatalf("runInternal(%q): exit %d (want %d)\nstderr = %q\nwant     %q\nstdout = %q\nwant     %q",
					testCase.subcommand, code, testCase.code, got, testCase.stderr, stdout.String(), testCase.stdout)
			}
		})
	}
}

// stageStdin makes os.Stdin read payload until the test ends.
func stageStdin(t *testing.T, payload string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	previous := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() {
		os.Stdin = previous
		_ = reader.Close()
	})
}

// TestRenamedInternalHooksAreRetiredAndLive holds retired.RenamedInternalHooks
// to the shipped retired lists and to this binary: each renamed hook is one the
// shipped lists retire, so install strips it, and each successor is a
// subcommand runInternal implements.
func TestRenamedInternalHooksAreRetiredAndLive(t *testing.T) {
	shipped := filepath.Join("..", "..", "..", filepath.FromSlash(retired.FileRel))
	raw, err := os.ReadFile(shipped)
	if err != nil {
		t.Fatalf("read the shipped retired lists: %v", err)
	}
	home := t.TempDir()
	stageRetiredClone(t, home, string(raw))
	lists, err := retired.LoadLists(home)
	if err != nil {
		t.Fatalf("load the shipped retired lists %s: %v", shipped, err)
	}
	if len(retired.RenamedInternalHooks) == 0 {
		t.Fatal("retired.RenamedInternalHooks is empty; want at least the reload-intercept rename")
	}
	for name, successor := range retired.RenamedInternalHooks {
		if !slices.ContainsFunc(lists.HookCommands, func(hook retired.HookCommand) bool {
			return hook.Subcommand == "internal "+name
		}) {
			t.Errorf("renamed hook %q is not retired by %s: hookCommands = %+v", name, shipped, lists.HookCommands)
		}
		if !slices.Contains(internalSubcommands, successor) {
			t.Errorf("renamed hook %q names successor %q, not in internalSubcommands %v",
				name, successor, internalSubcommands)
		}
	}
}
