package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
)

func TestChatDiscoveryDoesNotNeedAMachine(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "broken.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	check := func(args []string, want string) string {
		t.Helper()
		var out, diagnostics bytes.Buffer
		code := run(append([]string{"--config", bad}, args...), &out, &diagnostics)
		if code != 0 || diagnostics.Len() != 0 || !strings.Contains(out.String(), want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want %q", args, code, out.String(), diagnostics.String(), want)
		}
		return out.String()
	}
	for _, verb := range strings.Fields("new open switch status last read stream call ask watch capture keys recover name modal kill unkill end schedule reload space find save branch history ls comms resolve whoami") {
		want := "usage: pfm chat " + verb
		if verb == "whoami" {
			want = "usage: pfm whoami"
		}
		page := check([]string{"chat", "help", verb}, want)
		for _, option := range []string{"--help", "-h"} {
			if got := check([]string{"chat", verb, option}, want); got != page {
				t.Errorf("chat %s %s: got %q; help %s printed %q", verb, option, got, verb, page)
			}
		}
		if verb != "schedule" {
			check([]string{"chat", verb, "devbox:worker", "--help"}, want)
		}
	}
	for _, sub := range []string{"set", "ls", "rm"} {
		want := "usage: pfm chat schedule " + sub
		check([]string{"chat", "help", "schedule", sub}, want)
		check([]string{"chat", "schedule", "help", sub}, want)
		check([]string{"chat", "schedule", sub, "id", "-h"}, want)
	}
	check([]string{"chat", "call", "--to", "a,b", "hello", "--help"}, "--file PATH")
	check([]string{"chat", "ls", "--reap", "-h"}, "--reap")
	check([]string{"chat", "reload", "--then", "--help", "-h"}, "--pane")
	check([]string{"headless", "--help"}, "live chat")
	check([]string{"headless", "help", "run"}, "pfm chat new")
	check([]string{"headless", "transcript", "devbox:worker", "--help"}, "pfm chat read")
	check([]string{"headless", "--prompt", "--", "--help"}, "pfm headless exec")
}

func TestChatHelpNeverRoutesOrReaps(t *testing.T) {
	jailTest(t)
	ssh := useLinks(t, optLinks, func(string, string) deps.RunResult { return deps.RunResult{} })
	asked := serveCrosschat(t, emptyCrosschat)
	for _, args := range [][]string{
		{"call", "devbox:worker", "hi", "--help"},
		{"ask", "devbox:worker", "--help"},
		{"new", "--name", "devbox:worker", "hello", "-h"},
		{"ls", "--reap", "--help"},
		{"save", "--help"},
		{"name", "w1", "--help"},
		{"reload", "w1", "--help"},
	} {
		var out, errOut bytes.Buffer
		code := run(append([]string{"chat"}, args...), &out, &errOut)
		if code != 0 || !strings.Contains(out.String(), "pfm chat "+args[0]) || errOut.Len() != 0 {
			t.Fatalf("%q: exit %d, out %q, err %q", args, code, out.String(), errOut.String())
		}
		if len(*ssh) != 0 || len(asked()) != 0 {
			t.Fatalf("%q: ssh %q, crosschat %q", args, *ssh, asked())
		}
	}
}

func TestLiteralHelpIsNotDiscovery(t *testing.T) {
	for _, words := range []string{
		"chat call --then --help w1 hi", "chat call w1 --file --help", "chat ask w1 -- --help",
		"chat call -- w1 -h", "chat ask w1 explain -h output", "chat new seat explain the -h output",
		"chat new --name --help hello", "chat schedule set w1 --prompt --help", "chat keys w1 -- Escape -h",
		"chat reload then --help", "chat reload --then -h", "headless exec --prompt --help",
		"headless --engine-arg -h", "headless exec --files file -- --help",
	} {
		args := strings.Fields(words)
		if code, handled := chatHelp(args[0], args[1:], io.Discard, io.Discard); handled {
			t.Errorf("%q: literal argument treated as discovery (exit %d)", words, code)
		}
	}
}

func TestChatHelpUnknownTopic(t *testing.T) {
	for _, args := range [][]string{{"chat", "help", "no-such"}, {"chat", "schedule", "no-such", "--help"}} {
		var out, errOut bytes.Buffer
		code := run(args, &out, &errOut)
		line, _, _ := strings.Cut(errOut.String(), "\n")
		command := "pfm chat"
		if args[1] == "schedule" {
			command += " schedule"
		}
		if code != 2 || out.Len() != 0 || line != command+`: unknown command "no-such"` {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out.String(), errOut.String())
		}
	}
}
