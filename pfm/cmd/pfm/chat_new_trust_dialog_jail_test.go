//go:build jail

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/clock"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestChatNewRefusesAtTheClaudeFolderTrustDialogWithoutAKey: the dialog's
// default row is "No, exit", so an Escape or Enter sent to it ends the chat,
// and trusting a folder is the human's call. Whether the dialog is on screen
// when the chat boots ("now") or arrives after the composer ("late", met by the
// delivery-proof retry), chat new names the dialog, never claims the prompt
// went unrecorded, and presses nothing.
//
// The delivery proof waits on the clock chat new is handed, a fake here: "late"
// draws the dialog once that wait is armed (after the proof's only fleet
// lookup), and the retry runs because the test steps the fake past the
// proof window, never because time passed.
func TestChatNewRefusesAtTheClaudeFolderTrustDialogWithoutAKey(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	const signIn = "  Choose how you want to use Codex.\n\n> 1. Sign in with an account\n  2. Use an API key\n"
	// The codex rows are a start held at the sign-in screen: it gets no key, and
	// the launch names the hold in the words the --await path uses.
	for _, row := range []struct {
		arrival, screen, verb, dialog, cure string
		flags                               []string
	}{
		{arrival: "now"},
		{arrival: "late"},
		{arrival: "repository"},
		{arrival: "codex sign-in", screen: signIn, verb: "new", dialog: "Codex's sign-in screen", cure: "sign in there"},
		{
			arrival: "codex sign-in awaited", screen: signIn, verb: "run",
			dialog: "Codex's sign-in screen", cure: "sign in there", flags: []string{"--await"},
		},
	} {
		arrival := row.arrival
		t.Run(arrival, func(t *testing.T) {
			jail := newRunJail(t)
			defer jail.killSockets(t)
			keys := filepath.Join(jail.root, "stub-keys.log")
			release := filepath.Join(jail.root, "trust-release")
			if err := syscall.Mkfifo(release, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CC_STUB_TRUST", arrival)
			t.Setenv("CC_STUB_KEYS", keys)
			t.Setenv("CC_STUB_TRUST_RELEASE", release)
			args := []string{"--name", "untrusted worker", "--cwd", jail.root + "/work"}
			if row.screen != "" {
				dialog := filepath.Join(jail.root, "dialog")
				if err := os.WriteFile(dialog, []byte(row.screen), 0o600); err != nil {
					t.Fatal(err)
				}
				t.Setenv("CX_STUB_HOLD", dialog)
				t.Setenv("CX_STUB_KEYS", keys)
				args = append(append(args, "--engine", "codex"), row.flags...)
			}
			// Shorter than the proof's fleet-lookup cadence (3 s), so its one
			// lookup is the one at its start; it runs on the fake clock alone.
			restoreWindow := launchProofWindow
			launchProofWindow = 2500 * time.Millisecond
			t.Cleanup(func() { launchProofWindow = restoreWindow })
			runtime, err := pfmconfig.LoadRuntime("")
			if err != nil {
				t.Fatal(err)
			}
			fake := clock.NewFake(time.Unix(1_800_000_000, 0))

			var stdout, stderr bytes.Buffer
			done := make(chan int, 1)
			go func() {
				done <- runRun(testwait.Context(t), append(args, "a prompt for an untrusted folder"),
					&stdout, &stderr, runtime, paths.OSEnv{}, fake)
			}()
			code := -1
			proofWaiting := func() (bool, string) {
				return testwait.Blocked("headless.waitForNextPoll", "headless.Await")
			}
			if arrival == "late" {
				testwait.Until(t, "the delivery proof to arm its wait", proofWaiting)
				writer, err := os.OpenFile(release, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := writer.WriteString("draw\n"); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				testwait.Until(t, "the stub to draw the trust dialog", func() (bool, string) {
					_, statErr := os.Stat(keys + ".drawn")
					return statErr == nil, "dialog not drawn yet"
				})
			}
			if arrival == "late" || row.screen != "" {
				// Step the fake one armed wait at a time until chat new returns.
				testwait.Until(t, "chat new to return after the proof window", func() (bool, string) {
					select {
					case code = <-done:
						return true, ""
					default:
					}
					if waiting, _ := proofWaiting(); waiting {
						if step, due := fake.NextDue(); due {
							fake.Advance(step)
						}
					}
					return false, fake.String()
				})
			} else {
				code, _ = testwait.Receive(t, "chat new to return", done)
			}
			if code != codeUndelivered {
				t.Fatalf("run exit=%d, want %d (stdout=%q stderr=%q)",
					code, codeUndelivered, stdout.String(), stderr.String())
			}
			if row.screen == "" {
				if !strings.Contains(stderr.String(), "folder-trust dialog") ||
					!strings.Contains(stderr.String(), `choose the "Yes, I trust …" option`) {
					t.Fatalf("refusal = %q, want it to name the dialog and how to answer it", stderr.String())
				}
				if strings.Contains(stderr.String(), "never recorded the prompt") {
					t.Fatalf("refusal = %q, want the dialog named, not an unrecorded prompt", stderr.String())
				}
			}
			// The tty delivers keys in order: once the stub reads a sentinel typed after
			// the refusal, every key pfm sent before it has reached the stub's log.
			sockets, err := os.ReadDir(jail.tmuxDir)
			if err != nil || len(sockets) != 1 {
				t.Fatalf("jailed socket count=%d err=%v", len(sockets), err)
			}
			if row.screen != "" {
				socket := sockets[0].Name()
				want := fmt.Sprintf("pfm chat %s: the chat cannot start: Codex chat is alive in pane %%0 (%s), "+
					"held at %s; open it with `pfm chat open '%s'` and %s; pfm left it unanswered",
					row.verb, filepath.Join(jail.tmuxDir, socket), row.dialog, socket, row.cure)
				lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
				if got := lines[len(lines)-1]; got != want {
					t.Fatalf("refusal = %q, want %q", got, want)
				}
			}
			sentinel := exec.Command("tmux", "-S", filepath.Join(jail.tmuxDir, sockets[0].Name()),
				"send-keys", "-t", sockets[0].Name(), "-l", "Z")
			if output, err := sentinel.CombinedOutput(); err != nil {
				t.Fatalf("type the sentinel: %v: %s", err, output)
			}
			testwait.Until(t, "the stub to read the sentinel key", func() (bool, string) {
				_, statErr := os.Stat(keys + ".sentinel")
				return statErr == nil, "no sentinel yet"
			})
			if logged, err := os.ReadFile(keys); err == nil {
				t.Fatalf("the dialog was sent %d key(s); pfm must press nothing there",
					strings.Count(string(logged), "key"))
			} else if !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}
