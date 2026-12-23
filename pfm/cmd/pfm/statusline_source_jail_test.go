//go:build jail

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/statusline/source"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The real daemon under a scratch home, asked by fifteen chats at once: one git
// status for the repository, then its death seen by the next ask and its
// restart by the same readers.
func TestStatuslineSourceDaemonServesManyChatsWithOneGitAndComesBack(t *testing.T) {
	home := testjail.ShortRoot(t)
	repo := filepath.Join(home, "repo")
	for _, args := range [][]string{
		{"init", "-b", "main", repo},
		{
			"-C", repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "commit.gpgsign=false",
			"commit", "--allow-empty", "-m", "first",
		},
	} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, output)
		}
	}
	trace := filepath.Join(home, "trace")
	start := func() (stop func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(testwait.Context(t))
		command := exec.CommandContext(ctx, testPFMBinary, "internal", source.Verb)
		command.Env = append(os.Environ(), "PFM_HOME="+home, "HOME="+home, "GIT_TRACE2_EVENT="+trace)
		var output bytes.Buffer
		command.Stderr = &output
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		return func() {
			t.Helper()
			cancel() // SIGKILL: the socket file stays behind
			var exit *exec.ExitError
			if err := command.Wait(); !errors.As(err, &exit) || output.Len() != 0 {
				t.Fatalf("killed daemon: %v, stderr %q; want an exit error and no line", err, output.String())
			}
		}
	}
	readers := make([]*source.Reader, 15)
	for index := range readers {
		readers[index] = &source.Reader{
			Socket: source.Socket(home),
			Warn:   &bytes.Buffer{},
			Start:  func() error { return nil },
		}
	}
	served := func() {
		t.Helper()
		testwait.Until(t, "every chat holding the repository's status", func() (bool, string) {
			values := make([]string, len(readers))
			var asks sync.WaitGroup
			for index, reader := range readers {
				asks.Go(func() {
					answer, err := reader.Ask("git", repo)
					if values[index] = string(answer.Value) + answer.Error; err != nil {
						values[index] = err.Error()
					}
				})
			}
			asks.Wait()
			for _, value := range values {
				if value != `{"branch":"main","staged":0,"modified":0}` {
					return false, value
				}
			}
			return true, ""
		})
	}
	stop := start()
	served()
	started := sourceProcessStarts(t, trace)
	if len(started) == 0 {
		t.Fatal("the daemon fetched nothing")
	}
	for index, at := range started[1:] {
		if since := at.Sub(started[index]); since < 5*time.Second {
			t.Fatalf("two fetches %s apart for one repository, want 5s or more: %v", since, started)
		}
	}
	stop()
	for _, reader := range readers {
		if answer, err := reader.Ask("git", repo); err == nil {
			t.Fatalf("ask of a killed daemon = %+v, want an error", answer)
		}
	}
	stop = start()
	served()
	stop()
}

// The real daemon and a config file: fifteen chats share one run of a failing
// Codex read and of a configured command; a broken edit changes nothing, a good
// one ends the daemon with 75 and its successor serves the new source to the
// same readers.
func TestStatuslineSourceDaemonRunsConfiguredSourcesAndRereadsItsConfig(t *testing.T) {
	home := testjail.ShortRoot(t)
	ran := func(name string) int {
		body, err := os.ReadFile(filepath.Join(home, name+".ran"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		return strings.Count(string(body), "\n")
	}
	script := func(name, body string) string {
		path := filepath.Join(home, name)
		content := "#!/bin/sh\necho ran >> '" + path + ".ran'\n" + body + "\n"
		if err := testjail.WriteExecutable(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	codex := script("codex", "exit 1")
	weather := script("weather", "echo 12C")
	queue := script("queue", "echo 3 waiting")
	entry := func(name, command string) string {
		return `{"name":"` + name + `","argv":["` + command + `"],"ttl":"1h","timeout":"1m"}`
	}
	configPath := filepath.Join(home, "config.json")
	write := func(body string) {
		if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config := func(entries ...string) string {
		return `{"version":2,"codex":{"binary":"` + codex + `"},"statusline":{"sources":[` +
			strings.Join(entries, ",") + `]}}`
	}
	write(config(entry("weather", weather)))
	logPath := filepath.Join(home, "daemon.log")
	told := func() string {
		body, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	start := func() (wait func() error) {
		t.Helper()
		log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(
			testwait.Context(t),
			testPFMBinary,
			"--config",
			configPath,
			"internal",
			source.Verb,
		)
		command.Env = append(os.Environ(), "PFM_HOME="+home, "HOME="+home)
		command.Stderr = log
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		if err := log.Close(); err != nil {
			t.Fatal(err)
		}
		return command.Wait
	}
	readers := make([]*source.Reader, 15)
	for index := range readers {
		readers[index] = &source.Reader{
			Socket: source.Socket(home),
			Warn:   &bytes.Buffer{},
			Start:  func() error { return nil },
		}
	}
	held := func(name, key, value, fault string) {
		t.Helper()
		testwait.Until(t, "every chat holding "+name, func() (bool, string) {
			for _, reader := range readers {
				answer, err := reader.Ask(name, key)
				if err != nil {
					return false, err.Error()
				}
				if string(answer.Value) != value || !strings.HasPrefix(answer.Error, fault) ||
					(fault == "") != (answer.Error == "") {
					return false, string(answer.Value) + " " + answer.Error
				}
			}
			return true, ""
		})
	}
	codexHome := filepath.Join(home, ".codex")
	wait := start()
	held("weather", "weather", `"12C"`, "")
	held("codex-quota", codexHome, "null", "codex-quota: ")
	if got := []int{ran("weather"), ran("codex")}; got[0] != 1 || got[1] != 1 {
		t.Fatalf("15 chats ran weather and codex %v times, want once each", got)
	}

	write(`{"version":2,`)
	testwait.Until(t, "the broken edit told", func() (bool, string) {
		return strings.Contains(told(), "keeping the running sources: "), told()
	})
	held("weather", "weather", `"12C"`, "")

	write(config(entry("weather", weather), entry("queue", queue)))
	var exit *exec.ExitError
	if err := wait(); !errors.As(err, &exit) || exit.ExitCode() != 75 ||
		!strings.Contains(
			told(),
			"pfm internal statusline-source: the config changed; leaving so the next daemon reads it\n",
		) {
		t.Fatalf("after a good edit: %v, log %q; want exit 75 and its line", err, told())
	}
	wait = start()
	held("queue", "queue", `"3 waiting"`, "")
	write(config())
	if err := wait(); !errors.As(err, &exit) || exit.ExitCode() != 75 {
		t.Fatalf("after the sources left: %v, log %q; want exit 75", err, told())
	}
}

// sourceProcessStarts is when each process a GIT_TRACE2_EVENT file names
// started, a fetch's own children included.
func sourceProcessStarts(t *testing.T, path string) []time.Time {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var starts []time.Time
	for line := range strings.Lines(string(body)) {
		var event struct {
			Event string    `json:"event"`
			Time  time.Time `json:"time"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("%s: %v: %s", path, err, line)
		}
		if event.Event == "start" {
			starts = append(starts, event.Time)
		}
	}
	return starts
}
