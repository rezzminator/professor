//go:build jail

package hookentry

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/launchnotice"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// Jail: the starter's Ctrl-C is a real interrupt of this process.
func TestLaunchWarnsWhenTheFleetPromptCannotReachTheChat(t *testing.T) {
	for _, test := range []struct {
		name    string
		policy  string
		stage   bool
		warning bool
		// terminal: stdin and stderr are a terminal; wait: the launcher holds for Enter.
		terminal, wait bool
		// cancel: the starter presses Ctrl-C at the Enter prompt, before anything of the chat exists.
		cancel bool
	}{
		{"professor policy with no source clone", config.SystemPromptProfessor, false, true, true, true, false},
		{"professor policy with no source clone off a terminal", config.SystemPromptProfessor, false, true, false, false, false},
		{"professor policy with the composed prompt staged", config.SystemPromptProfessor, true, false, true, false, false},
		{"production policy needs no prompt", config.SystemPromptProduction, false, false, true, false, false},
		{"professor policy with no source clone, Ctrl-C at the prompt", config.SystemPromptProfessor, false, true, true, false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := typeIn(t, nil)
			rig.runtime.Config.Claude.SystemPrompt = test.policy
			if test.stage {
				if err := paths.WriteSourceRepoMarker(rig.home, t.TempDir()); err != nil {
					t.Fatal(err)
				}
				promptPath, err := action.ProfessorPromptPath(rig.home)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(promptPath, []byte("professor prompt\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			enter := strings.NewReader("\n")
			var input io.Reader = enter
			var finishRead func()
			if test.cancel {
				// The test process outlives the interrupt whatever the launcher does.
				guard := make(chan os.Signal, 1)
				signal.Notify(guard, os.Interrupt)
				t.Cleanup(func() { signal.Stop(guard) })
				released := make(chan struct{})
				finished := make(chan struct{})
				finishRead = func() { close(released); <-finished }
				input = interruptingReader{released: released, finished: finished, ended: testwait.Context(t).Done()}
			}
			t.Cleanup(launchnotice.Replace(input, test.terminal))
			if finishRead != nil {
				t.Cleanup(finishRead)
			}
			var stderr bytes.Buffer
			code := LaunchWith([]string{"--real", "/opt/claude", "--cwd", rig.dir, "--"},
				&rig.stdout, &stderr, rig.runtime, &paths.MapEnv{Values: rig.env}, rig.runner)
			wantCode := 0
			if test.cancel {
				wantCode = 130
			} else if waited := enter.Len() == 0; waited != test.wait {
				t.Fatalf("read Enter = %t, want %t: %q", waited, test.wait, stderr.String())
			}
			if code != wantCode || (rig.ran == nil) != test.cancel {
				t.Fatalf("launch = %d, became %q; want %d: %s", code, rig.ran, wantCode, stderr.String())
			}
			const want = "Claude started WITHOUT its system prompt file"
			if got := strings.Contains(stderr.String(), want); got != test.warning {
				t.Fatalf("stderr warns=%t, want %t: %q", got, test.warning, stderr.String())
			}
		})
	}
}

// Jail: the subject is a real tmux server dropping a done signal sent before a separate waiter connected (the
// launch hung for good); the client that releases the pane is the one waiting for done, so no signal precedes its
// wait. The crosschat of this test starts, in that server, the line pfm's own seat launcher becomes.
func TestLaunchReleasesThePaneFromItsDoneWaiter(t *testing.T) {
	realTmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	for _, exitStatus := range []int{0, 7} {
		t.Run(strconv.Itoa(exitStatus), func(t *testing.T) {
			testjail.TmuxServer(t)
			rig := typeIn(t, nil)
			typedAtTerminal = func() bool { return false }
			// Record every tmux client's argv, then run the real tmux.
			calls := filepath.Join(rig.home, "tmux.calls")
			tmux := filepath.Join(rig.home, "bin", "tmux")
			wrapper := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + cmdparse.Quote(calls) +
				"\nexec " + cmdparse.Quote(realTmux) + " \"$@\"\n"
			if err := testjail.WriteExecutable(tmux, []byte(wrapper), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", filepath.Dir(tmux)+string(os.PathListSeparator)+os.Getenv("PATH"))
			socketPath := filepath.Join(rig.runtime.Paths.TmuxDir, "cc-1-2-3")
			rig.fake.Answer = func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
				var asked struct{ Env []string }
				if err := json.Unmarshal([]byte(call.Args), &asked); err != nil {
					return chatrouter.FakeAnswer{Exit: 1, Text: err.Error(), Failed: true}
				}
				for _, entry := range asked.Env {
					raw, found := strings.CutPrefix(entry, chatrouter.EnvSeatRecipe+"=")
					if !found {
						continue
					}
					recipe, err := chatrouter.DecodeSeatRecipe(raw)
					if err != nil || recipe.Waiter == nil {
						return chatrouter.FakeAnswer{Exit: 1, Text: "the recipe names no waiter", Failed: true}
					}
					line := awaited(
						*recipe.Waiter,
						[]string{"sh", "-c", "exit " + strconv.Itoa(exitStatus)},
						tmux,
						socketPath,
					)
					if output, err := exec.Command(realTmux, "-f", "/dev/null", "-S", socketPath, "new-session", "-d",
						line).CombinedOutput(); err != nil {
						return chatrouter.FakeAnswer{Exit: 1, Text: string(output), Failed: true}
					}
				}
				return chatrouter.FakeAnswer{JSON: map[string]any{"chat_id": "chat-1"}}
			}
			if code := rig.claude(
				"hi",
			); code != exitStatus ||
				rig.stdout.String() != "pfm launch: cc-1-2-3 cc-1-2-3\n" ||
				rig.stderr.Len() != 0 {
				t.Fatalf(
					"completed launch = %d %q %q, want %d",
					code,
					rig.stdout.String(),
					rig.stderr.String(),
					exitStatus,
				)
			}
			start, done := "pfm-launch-start-cc-1-2-3", "pfm-launch-done-cc-1-2-3"
			want := []string{
				"-S " + socketPath + " wait-for " + start,
				"-S " + socketPath + " wait-for -S " + done,
				"-S " + socketPath + " wait-for -S " + start + " ; wait-for " + done,
			}
			recorded, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			var waits []string
			for _, line := range strings.Split(strings.TrimSpace(string(recorded)), "\n") {
				if fields := strings.Fields(line); len(fields) > 2 && fields[2] == "wait-for" {
					waits = append(waits, line)
				}
			}
			slices.Sort(waits)
			slices.Sort(want)
			if !reflect.DeepEqual(waits, want) {
				t.Fatalf("tmux wait-for clients (%s):\n got %q\nwant %q", calls, waits, want)
			}
		})
	}
}
