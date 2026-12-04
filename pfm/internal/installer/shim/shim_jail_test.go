//go:build jail

package shim

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/creack/pty"

	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// jailedZshCommand builds the zsh invocation these tests run their scripts in.
//
// Two things make it a JAIL rather than merely "zsh with a different HOME".
// `-f` skips every user rc file, and ZDOTDIR is dropped from the environment.
// Both are needed: zsh resolves .zshenv through $ZDOTDIR, which defaults to
// $HOME but is INHERITED when it is already set, so overriding HOME alone
// leaves the developer's OWN .zshenv sourced into the test while $HOME points
// at the temp dir. An rc line that is fine on the real home but fails under
// the temp one — a `. "$HOME/.cargo/env"` that is not there — then fails the
// test for a reason that has nothing to do with the shim being tested, and the
// failure names the developer's dotfile rather than anything this package owns.
func jailedZshCommand(zsh, script, home string, extraEnv ...string) *exec.Cmd {
	command := exec.Command(zsh, "-f", "-c", script)
	environment := make([]string, 0, len(os.Environ())+1+len(extraEnv))
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "ZDOTDIR=") {
			continue
		}
		environment = append(environment, entry)
	}
	environment = append(environment, "HOME="+home)
	environment = append(environment, extraEnv...)
	command.Env = environment
	return command
}

func TestShimSyntaxAndResource(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	shimPath := embeddedShimPath(t)
	if output, err := exec.Command(zsh, "-n", shimPath).CombinedOutput(); err != nil {
		t.Fatalf("zsh -n: %v: %s", err, output)
	}

	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeShimFile(t, filepath.Join(binDir, "pfm"), "#!/bin/sh\nprintf 'pfm=%s\\n' \"$*\"\n")
	script := "source " + quoteZsh(shimPath) + "\n" +
		"source " + quoteZsh(shimPath) + "\n" +
		`"$HOME/.local/bin/pfm" --version` + "\n"
	command := jailedZshCommand(zsh, script, home)
	output, err := command.CombinedOutput()
	if err != nil || string(output) != "pfm=--version\n" {
		t.Fatalf("source shim twice: err=%v output=%q", err, output)
	}
}

func TestCxHandsArgumentsToCodexLaunch(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeShimFile(t, filepath.Join(binDir, "pfm"), "#!/bin/sh\nexit 0\n")
	script := "source " + quoteZsh(embeddedShimPath(t)) + "\n" +
		"_cx_server() { print -r -- \"$3\" }\n" +
		"_pfm_selfswitch() { return 0 }\n" +
		"cx --resume 'literal prompt'\n"
	// cx() only runs its terminal dance under `[[ -o interactive ]]` (F11), so this drives it
	// with `-i` even without a tty: real interactivity is covered separately by
	// TestCxAttachKeepsTheShellOutsideABunker over a PTY.
	command := jailedZshCommand(zsh, script, home)
	command.Args = append([]string{command.Args[0], "-i"}, command.Args[1:]...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("cx: %v: %s", err, output)
	}
	want := `"` + filepath.Join(home, ".local", "bin", "pfm") + `" internal codex-launch --resume literal\ prompt`
	if strings.TrimSpace(string(output)) != want {
		t.Fatalf("run=%q, want %q", output, want)
	}
}

// TestClaudeCodexCxSkipTerminalOwnershipWithoutHelpers pins F11: an agent tool
// shell replays a snapshot of the shim that keeps claude()/codex()/cx() but
// drops every `_`-prefixed helper, and is never interactive. All three must
// still run their underlying command and return its exit status cleanly —
// no "command not found" from a terminal-ownership call the guard should
// have skipped.
func TestClaudeCodexCxSkipTerminalOwnershipWithoutHelpers(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	fakeBin := filepath.Join(home, "fakebin")
	for _, directory := range []string{binDir, fakeBin} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeShimFile(t, filepath.Join(binDir, "pfm"), "#!/bin/sh\nexit 0\n")
	writeShimFile(t, filepath.Join(binDir, "claude"), "#!/bin/sh\nexit 7\n")
	writeShimFile(t, filepath.Join(fakeBin, "codex"), "#!/bin/sh\nexit 9\n")
	script := "source " + quoteZsh(embeddedShimPath(t)) + "\n" +
		// Simulate the snapshot: every `_`-prefixed helper is gone, but the
		// callable functions survive.
		"unfunction -m '_*'\n" +
		"claude; print -r -- \"claude=$?\"\n" +
		"codex; print -r -- \"codex=$?\"\n" +
		"cx --resume x; print -r -- \"cx=$?\"\n" +
		"pfm; print -r -- \"pfm=$?\"\n"
	command := jailedZshCommand(
		zsh, script, home,
		"PATH="+binDir+string(os.PathListSeparator)+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("claude/codex/cx without helpers: %v: %s", err, output)
	}
	got := string(output)
	for _, want := range []string{"claude=7", "codex=0", "cx: needs an interactive terminal", "cx=1", "pfm=0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("output=%q, want %q", got, want)
		}
	}
	if got != "claude=7\ncodex=0\ncx: needs an interactive terminal; from a script use: pfm chat new {name} --engine codex\ncx=1\npfm=0\n" {
		t.Fatalf("a terminal-ownership helper was called although undefined: %q", got)
	}
}

func TestShimCanBeResourcedWithForeignReadOnlyPFMBinParameter(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeShimFile(t, filepath.Join(binDir, "pfm"), "#!/bin/sh\nprintf 'shim-ok\\n'\n")
	shimPath := embeddedShimPath(t)
	script := `typeset -gr _PFM_BIN=/foreign/read-only/value
source ` + quoteZsh(shimPath) + `
source ` + quoteZsh(shimPath) + `
"$HOME/.local/bin/pfm"
`
	command := jailedZshCommand(zsh, script, home)
	output, err := command.CombinedOutput()
	if err != nil || string(output) != "shim-ok\n" {
		t.Fatalf("resource shim with foreign read-only parameter: err=%v output=%q", err, output)
	}
}

// cx attaches the chat's tmux client where it was typed. A terminal outside
// Herdr keeps its shell: the client is the shell's child, and when it returns
// the prompt is back with the attach's status. A vsct bunker pane exec's the
// client, so the viewport dies with the tab. In a Herdr pane pfm births the
// chat as a native seat in its own tab (_cx_server returns 3): nothing is
// attached and the pane's shell stays.
func TestCxAttachKeepsTheShellOutsideABunker(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script is not installed")
	}
	const createdServer = fakeExitClosePFM + "printf '1\\n'\n"
	cases := []struct {
		name      string
		prelude   string
		pfm       string
		status    string
		answer    string
		wantTmux  bool
		wantAsked string
		want      string
	}{
		{
			name:     "a terminal outside Herdr attaches as a child and gets its prompt back",
			prelude:  "unset HERDR_ENV",
			pfm:      createdServer,
			status:   "75",
			answer:   "0",
			wantTmux: true,
			want:     "1\nSHELL-CAME-BACK 75\n",
		},
		{
			name:      "a vsct bunker pane attaches as a child and keeps its shell when the chat ends",
			prelude:   "export TMUX=/tmp/pfm-shim-test/vsct,1,0",
			pfm:       createdServer,
			status:    "0",
			answer:    "1",
			wantTmux:  true,
			wantAsked: "internal exit-close --status 0\n",
			want:      "1\nSHELL-CAME-BACK 0\n",
		},
		{
			name:      "a vsct bunker pane closes on a full close",
			prelude:   "export TMUX=/tmp/pfm-shim-test/vsct,1,0",
			pfm:       createdServer,
			status:    "75",
			answer:    "0",
			wantTmux:  true,
			wantAsked: "internal exit-close --status 75\n",
			want:      "1\n",
		},
		{
			name:    "a Herdr pane attaches nothing and keeps its shell",
			prelude: "export HERDR_ENV=1",
			pfm:     "#!/bin/sh\nexit 3\n",
			status:  "0",
			want:    "SHELL-CAME-BACK 0\n",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			home := t.TempDir()
			fakeBin := filepath.Join(home, "fake-bin")
			if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(fakeBin, 0o700); err != nil {
				t.Fatal(err)
			}
			writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"), testCase.pfm)
			writeShimFile(t, filepath.Join(fakeBin, "tmux"), `#!/bin/sh
case " $* " in *" attach "*) printf '%s\n' "$$" > "$SHIM_TMUX_PID"; exit "$SHIM_TMUX_STATUS" ;; esac
`)
			shellPID := filepath.Join(home, "shell.pid")
			tmuxPID := filepath.Join(home, "tmux.pid")
			driver := filepath.Join(home, "driver.zsh")
			writeShimFile(t, driver,
				"source "+quoteZsh(embeddedShimPath(t))+"\n"+
					"print -r -- \"$$\" > \"$SHIM_SHELL_PID\"\n"+
					testCase.prelude+"\n"+
					"cx\n"+
					"print -r -- \"SHELL-CAME-BACK $?\"\n",
			)
			command, err := testjail.PTYCommand(zsh, "-fi", driver)
			if err != nil {
				t.Fatal(err)
			}
			command.Env = append(
				os.Environ(),
				"HOME="+home,
				"PATH="+fakeBin+":"+os.Getenv("PATH"),
				"TMUX=",
				"HERDR_ENV=",
				"TERM=dumb",
				"SHIM_SHELL_PID="+shellPID,
				"SHIM_TMUX_PID="+tmuxPID,
				"SHIM_TMUX_STATUS="+testCase.status,
				"SHIM_CLOSE_ANSWER="+testCase.answer,
			)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("drive interactive shim: %v: %s", err, output)
			}
			if asked := exitCloseAsked(t, home); asked != testCase.wantAsked {
				t.Fatalf("pfm asked %q, want %q", asked, testCase.wantAsked)
			}
			shell := strings.TrimSpace(readShimFile(t, shellPID))
			tmuxBytes, readErr := os.ReadFile(tmuxPID)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read %s: %v", tmuxPID, readErr)
			}
			tmux := strings.TrimSpace(string(tmuxBytes))
			if got := tmux != ""; got != testCase.wantTmux {
				t.Fatalf("tmux attached=%v (pid %q), want %v", got, tmux, testCase.wantTmux)
			}
			if tmux != "" && tmux == shell {
				t.Fatalf("tmux pid=%s is the shell's own: the attach replaced the shell", tmux)
			}
			if got := strings.ReplaceAll(testjail.PTYOutput(output), "\r\n", "\n"); got != testCase.want {
				t.Fatalf("output after cx = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestPfmOwnTerminalClosesOwnedAndPreservesOthers pins `_pfm_own_terminal`
// itself, not just a caller that happens to reach it: a Herdr pane's own
// shell and a vsct bunker pane ask pfm and are closed (the process exits,
// nothing after it runs) only on its yes; on its no, and in every other shell,
// the function returns the exit status without asking: a terminal outside
// Herdr, a chat's tmux pane inside Herdr, a script.
func TestPfmOwnTerminalClosesOwnedAndPreservesOthers(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	shimPath := embeddedShimPath(t)

	ttyCases := []struct {
		name      string
		prelude   string
		status    string
		answer    string
		wantAsked bool
		want      string
	}{
		{
			name:    "keeps a terminal outside Herdr on a full close",
			prelude: "unset HERDR_ENV",
			status:  "75",
			answer:  "0",
			want:    "after=75\n",
		},
		{
			name: "closes a Herdr pane's shell on pfm's yes", prelude: "export HERDR_ENV=1", status: "75", answer: "0",
			wantAsked: true, want: "",
		},
		{
			name: "keeps a Herdr pane's shell on pfm's no", prelude: "export HERDR_ENV=1", status: "0", answer: "1",
			wantAsked: true, want: "after=0\n",
		},
		{
			name: "keeps a Herdr pane's shell after a failed harness", prelude: "export HERDR_ENV=1", status: "3",
			answer: "1", wantAsked: true, want: "after=3\n",
		},
		{
			name:    "keeps a chat's tmux pane inside Herdr",
			prelude: "export HERDR_ENV=1 TMUX=/tmp/pfm-shim-test/cc-1,1,0",
			status:  "75", answer: "0",
			want: "after=75\n",
		},
		{
			name: "closes a vsct bunker pane on pfm's yes", prelude: "export TMUX=/tmp/pfm-shim-test/vsct,1,0",
			status: "75", answer: "0", wantAsked: true, want: "",
		},
	}
	for _, testCase := range ttyCases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := exec.LookPath("script"); err != nil {
				t.Skip("script is not installed")
			}
			home := t.TempDir()
			if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
				t.Fatal(err)
			}
			writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"), fakeExitClosePFM)
			driver := filepath.Join(home, "driver.zsh")
			writeShimFile(t, driver,
				"source "+quoteZsh(shimPath)+"\n"+
					testCase.prelude+"\n"+
					"_pfm_own_terminal "+testCase.status+"\n"+
					"print -r -- \"after=$?\"\n",
			)
			command, err := testjail.PTYCommand(zsh, "-fi", driver)
			if err != nil {
				t.Fatal(err)
			}
			command.Env = append(os.Environ(), "HOME="+home, "TMUX=", "HERDR_ENV=", "TERM=dumb",
				"SHIM_CLOSE_ANSWER="+testCase.answer)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("owned terminal: %v: %s", err, output)
			}
			wantAsked := ""
			if testCase.wantAsked {
				wantAsked = "internal exit-close --status " + testCase.status + "\n"
			}
			if asked := exitCloseAsked(t, home); asked != wantAsked {
				t.Fatalf("pfm asked %q, want %q", asked, wantAsked)
			}
			if got := strings.ReplaceAll(testjail.PTYOutput(output), "\r\n", "\n"); got != testCase.want {
				t.Fatalf("output after _pfm_own_terminal %s = %q, want %q", testCase.status, got, testCase.want)
			}
		})
	}

	t.Run("drains the terminal's late replies before handing a kept Herdr pane its prompt", func(t *testing.T) {
		home := t.TempDir()
		gate := filepath.Join(home, "reply-sent")
		if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
			t.Fatal(err)
		} else if err := syscall.Mkfifo(gate, 0o600); err != nil {
			t.Fatal(err)
		}
		// pfm answers "keep the shell" only once the terminal's colour reply sits in the tty's input;
		// the key typed after the prompt came back must be the first thing the shell reads.
		writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"),
			"#!/bin/sh\nexec 3<>"+quoteZsh(gate)+"; read -r _ <&3\nexit 1\n")
		driver := filepath.Join(home, "driver.zsh")
		writeShimFile(t, driver, "source "+quoteZsh(shimPath)+"\nexport HERDR_ENV=1\nstty -echo\nprint ready\n"+
			"_pfm_own_terminal 0; print \"kept=$?\"\nread -s -k 1 next; print -r -- \"next=${(q)next}\"; print end\n")
		shell := exec.Command(zsh, "-fi", driver)
		shell.Env = append(os.Environ(), "HOME="+home, "TMUX=", "HERDR_ENV=", "TERM=dumb")
		terminal, err := pty.Start(shell)
		if err != nil {
			t.Fatalf("start the owned terminal: %v", err)
		}
		t.Cleanup(func() { _ = shell.Process.Kill(); _ = terminal.Close() })
		var mu sync.Mutex
		var output bytes.Buffer
		go func() {
			for chunk := make([]byte, 256); ; {
				n, readErr := terminal.Read(chunk)
				mu.Lock()
				output.Write(chunk[:n])
				mu.Unlock()
				if readErr != nil {
					return
				}
			}
		}()
		seen := func() string { mu.Lock(); defer mu.Unlock(); return strings.ReplaceAll(output.String(), "\r\n", "\n") }
		send := func(after, input string) {
			testwait.Until(t, after, func() (bool, string) { return strings.Contains(seen(), after), seen() })
			if _, err := terminal.WriteString(input); err != nil {
				t.Fatalf("type %q: %v", input, err)
			}
		}
		send("ready", "\x1b]11;rgb:0000/0000/0000\x1b\\")
		if err := os.WriteFile(gate, []byte("sent\n"), 0o600); err != nil { // opens once pfm holds the FIFO
			t.Fatalf("release pfm's answer: %v", err)
		}
		send("kept=0", "Z")
		testwait.Until(t, "end\n", func() (bool, string) { return strings.Contains(seen(), "end\n"), seen() })
		if got, want := seen(), "ready\nkept=0\nnext=Z\nend\n"; got != want {
			t.Fatalf("kept Herdr pane output = %q, want %q", got, want)
		}
	})

	t.Run("preserves a script or nested-chat shell", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"), "#!/bin/sh\nexit 0\n")
		script := "source " + quoteZsh(shimPath) + "\n" +
			"_pfm_own_terminal 3\n" +
			"print -r -- \"after=$?\"\n"
		output, err := jailedZshCommand(zsh, script, home).CombinedOutput()
		if err != nil {
			t.Fatalf("non-owning shell: %v: %s", err, output)
		}
		if string(output) != "after=3\n" {
			t.Fatalf("a non-owning shell was not preserved: %q", output)
		}
	})
}

func TestShimAutoOpenDefersDisarmsAndMapsLegacyValuesToPicker(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	shimPath := embeddedShimPath(t)
	home := t.TempDir()
	fakeBin := filepath.Join(home, "fake-bin")
	for _, directory := range []string{filepath.Join(home, ".local", "bin"), fakeBin} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"), `#!/bin/sh
if [ "$#" -eq 0 ]; then printf 'picker\n' >> "$SHIM_AUTO_LOG"; fi
if [ "$1" = internal ] && [ "$2" = chat-server ]; then shift 2; printf 'create %s\n' "$*" >> "$SHIM_AUTO_LOG"; fi
if [ "$1" = internal ] && [ "$2" = herdr-shell ]; then printf 'ask %s %s\n' "$3" "$HERDR_PANE_ID" >> "$SHIM_AUTO_LOG"; printf '%s\n' "$SHIM_RESUME_PENDING"; fi
`)
	writeShimFile(t, filepath.Join(fakeBin, "tmux"), `#!/bin/sh
printf 'launch %s\n' "$*" >> "$SHIM_AUTO_LOG"
`)
	writeShimFile(t, filepath.Join(fakeBin, "rm"), `#!/bin/sh
printf 'EVALUATED %s\n' "$*" >> "$SHIM_AUTO_LOG"
`)

	cases := []struct {
		name    string
		environ []string
		want    []string
		absent  []string
	}{
		{
			name:    "managed profile",
			environ: []string{"PFM_AUTO_OPEN=pfm"},
			want:    []string{"picker"},
			absent:  []string{"ask "},
		},
		{
			name:    "Herdr restored pane yields to Herdr's resume",
			environ: []string{"PFM_AUTO_OPEN=pfm", "HERDR_PANE_ID=w1:p1", "SHIM_RESUME_PENDING=pending"},
			want:    []string{"ask resume-pending w1:p1"},
			absent:  []string{"picker"},
		},
		{
			name:    "Herdr fresh pane opens the picker",
			environ: []string{"PFM_AUTO_OPEN=pfm", "HERDR_PANE_ID=w1:p2", "SHIM_RESUME_PENDING=no"},
			want:    []string{"ask resume-pending w1:p2", "picker"},
		},
		{
			name:    "Herdr restored pane yields a Codex auto-open too",
			environ: []string{"PFM_AUTO_OPEN=cx", "HERDR_PANE_ID=w1:p3", "SHIM_RESUME_PENDING=pending"},
			want:    []string{"ask resume-pending w1:p3"},
			absent:  []string{"create ", "launch "},
		},
		{name: "legacy managed profile", environ: []string{"CC_AUTO_OPEN=pfm"}, want: []string{"picker"}},
		{name: "legacy truthy", environ: []string{"CC_AUTO_OPEN=1"}, want: []string{"picker"}},
		{
			name:    "retired cc",
			environ: []string{"CC_AUTO_OPEN=cc"},
			want:    []string{"picker"},
			absent:  []string{"launch "},
		},
		{
			name:    "retired cc2",
			environ: []string{"CC_AUTO_OPEN=cc2"},
			want:    []string{"picker"},
			absent:  []string{"launch "},
		},
		{name: "retired VS Code spelling", environ: []string{"VSCODE_AUTO_CC=1"}, want: []string{"picker"}},
		{
			name:    "Codex survives",
			environ: []string{"PFM_AUTO_OPEN=cx"},
			want:    []string{"create cx-", "codex", "launch "},
		},
		{
			name:    "unknown is never evaluated",
			environ: []string{"PFM_AUTO_OPEN=rm -rf /"},
			want:    []string{"picker"},
			absent:  []string{"EVALUATED"},
		},
		{name: "unset", absent: []string{"picker", "create ", "launch "}},
		{
			name:    "app launched from a chat",
			environ: []string{"PFM_AUTO_OPEN=pfm", "CLAUDECODE=1", "TMUX=/private/tmp/chat,1,0"},
			want:    []string{"picker"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			writeShimFile(t, log, "")
			got := runAutoOpenShell(t, zsh, shimPath, home, fakeBin, log, testCase.environ,
				"print -r -- one\nprint -r -- two\nprint -r -- three\n")
			for _, wanted := range testCase.want {
				if !strings.Contains(got, wanted) {
					t.Fatalf("auto-open log %q lacks %q", got, wanted)
				}
			}
			for _, unwanted := range testCase.absent {
				if strings.Contains(got, unwanted) {
					t.Fatalf("auto-open log %q contains %q", got, unwanted)
				}
			}
			if pickers, launches := strings.Count(
				got,
				"picker\n",
			), strings.Count(
				got,
				"create ",
			); pickers > 1 ||
				launches > 1 {
				t.Fatalf("auto-open fired more than once (pickers=%d launches=%d): %q", pickers, launches, got)
			}
		})
	}

	log := filepath.Join(home, "inherit-log")
	writeShimFile(t, log, "")
	inherited := runAutoOpenShell(t, zsh, shimPath, home, fakeBin, log,
		[]string{"PFM_AUTO_OPEN=pfm", "CC_AUTO_OPEN=1", "VSCODE_AUTO_CC=1"},
		`print -r -- "leaked=${PFM_AUTO_OPEN-no}${CC_AUTO_OPEN-no}${VSCODE_AUTO_CC-no}" >> "$SHIM_AUTO_LOG"`+"\n")
	if inherited != "picker\nleaked=nonono\n" {
		t.Fatalf("auto-open left its variables in the environment: %q", inherited)
	}

	// An app launched from inside a chat hands its terminals the chat's identity; the shell
	// clears exactly the keys the VS Code profile nulls, so the picker never sees a chat's tmux.
	log = filepath.Join(home, "chat-env-log")
	writeShimFile(t, log, "")
	cleared := runAutoOpenShell(
		t,
		zsh,
		shimPath,
		home,
		fakeBin,
		log,
		[]string{
			"PFM_AUTO_OPEN=pfm",
			"CLAUDECODE=1",
			"CLAUDE_CODE_SESSION_ID=s",
			"CLAUDE_CODE_CHILD_SESSION=1",
			"TMUX=/private/tmp/chat,1,0",
			"TMUX_PANE=%0",
		},
		`print -r -- "chat=${CLAUDECODE-no}${CLAUDE_CODE_SESSION_ID-no}${CLAUDE_CODE_CHILD_SESSION-no}${TMUX-no}${TMUX_PANE-no}" >> "$SHIM_AUTO_LOG"`+"\n",
	)
	if cleared != "picker\nchat=nonononono\n" {
		t.Fatalf("auto-open kept the chat environment its app inherited: %q", cleared)
	}
}

// TestShimAutoOpenClearsAnInheritedChatEnvAndSaysSoOnAnInteractiveTTY pins
// the VS-Code-relaunched-from-a-chat case: PFM_AUTO_OPEN set AND CLAUDECODE
// set AND a real tty on stderr (via testjail.PTYCommand, the only way this repo
// drives [[ -t 2 ]] true) must print the named stderr line. A script run under
// `zsh -fi` never draws a prompt, so the precmd hook cannot fire here; the
// "app launched from a chat" case of
// TestShimAutoOpenDefersDisarmsAndMapsLegacyValuesToPicker pins that the
// picker still opens — the old skip left every new terminal at a dead prompt.
func TestShimAutoOpenClearsAnInheritedChatEnvAndSaysSoOnAnInteractiveTTY(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script is not installed")
	}
	shimPath := embeddedShimPath(t)
	home := t.TempDir()
	binDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeShimFile(t, filepath.Join(binDir, "pfm"), `#!/bin/sh
printf 'PICKER-LAUNCHED\n'
`)
	driver := filepath.Join(home, "driver.zsh")
	writeShimFile(t, driver, "source "+quoteZsh(shimPath)+"\n")

	command, err := testjail.PTYCommand(zsh, "-fi", driver)
	if err != nil {
		t.Fatal(err)
	}
	command.Env = append(os.Environ(),
		"HOME="+home,
		"PATH="+binDir+":/usr/bin:/bin",
		"TERM=dumb",
		"PFM_AUTO_OPEN=pfm",
		"CLAUDECODE=1",
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("run auto-open shell on a pty: %v: %s", err, output)
	}
	got := testjail.PTYOutput(output)
	// The pty turns the shim's newline into CR LF.
	want := "pfm: cleared a chat environment (CLAUDECODE=1) this terminal inherited from its app —" +
		" relaunch the app outside any chat to stop it\r\n"
	if got != want {
		t.Fatalf("interactive tty with inherited CLAUDECODE = %q, want %q", got, want)
	}
}

func runAutoOpenShell(t *testing.T, zsh, shimPath, home, fakeBin, log string, environ []string, body string) string {
	t.Helper()
	command := exec.Command(zsh, "-f", "-i", "+m")
	command.Stdin = strings.NewReader("source " + quoteZsh(shimPath) + "\n" + body)
	command.Env = append([]string{
		"HOME=" + home,
		"PATH=" + fakeBin + ":/usr/bin:/bin",
		"TERM=dumb",
		"SHIM_AUTO_LOG=" + log,
	}, environ...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("run auto-open shell: %v: %s", err, output)
	}
	return readShimFile(t, log)
}

func writeShimFile(t *testing.T, path, content string) {
	t.Helper()
	if err := testjail.WriteExecutable(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func readShimFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func embeddedShimPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "assets", "shim", "pfm.zsh")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("embedded shim asset %s: %v", path, err)
	}
	return path
}

func quoteZsh(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

// TestPickerHandsTheTerminalToTheChatOnlyInAHerdrPane pins where the picker
// typed into a terminal leaves its shell. Outside Herdr the shim runs pfm as
// is: pfm attaches the chosen chat as the shell's child, and when the chat ends
// or is detached the prompt is back. In a Herdr pane the shim runs the action
// the picker chose as the shell's child, gets its prompt back when the chat
// ends, and ENDS the shell only on a full close pfm confirms, so the pane goes
// with a killed chat; Esc (no action line) and a failed pfm keep it. The fake
// pfm behaves as action.Dispatch does: it execs the attach itself when stdout
// is a terminal and prints the one-line action otherwise.
func TestPickerHandsTheTerminalToTheChatOnlyInAHerdrPane(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script is not installed")
	}
	const chooser = fakeExitClosePFM + `if [ "$#" -ne 0 ]; then exit 64; fi
if [ -t 1 ]; then TMUX= exec tmux -L cc-1-2-3 attach -t cc-1-2-3; fi
printf '%s\n' 'TMUX= tmux -L cc-1-2-3 attach -t cc-1-2-3'
`
	cases := []struct {
		name      string
		pfm       string
		prelude   string
		status    string
		answer    string
		wantShell bool
		wantTmux  string
	}{
		{
			name:      "a chosen chat outside Herdr returns to the prompt",
			prelude:   "unset HERDR_ENV",
			pfm:       chooser,
			status:    "75",
			answer:    "0",
			wantShell: true, wantTmux: "tmux -L cc-1-2-3 attach -t cc-1-2-3 TMUX=[]\n",
		},
		{
			name:      "a chosen chat in a Herdr pane returns to the prompt when it ends",
			prelude:   "export HERDR_ENV=1",
			pfm:       chooser,
			status:    "0",
			answer:    "1",
			wantShell: true, wantTmux: "tmux -L cc-1-2-3 attach -t cc-1-2-3 TMUX=[]\n",
		},
		{
			name:      "a chosen chat in a Herdr pane ends the shell on a full close",
			prelude:   "export HERDR_ENV=1",
			pfm:       chooser,
			status:    "75",
			answer:    "0",
			wantShell: false, wantTmux: "tmux -L cc-1-2-3 attach -t cc-1-2-3 TMUX=[]\n",
		},
		{
			name:      "Esc in a Herdr pane returns to the prompt",
			prelude:   "export HERDR_ENV=1",
			pfm:       "#!/bin/sh\nexit 0\n",
			wantShell: true,
		},
		{
			name:      "a failed picker in a Herdr pane returns to the prompt",
			prelude:   "export HERDR_ENV=1",
			pfm:       "#!/bin/sh\nexit 1\n",
			wantShell: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			home := t.TempDir()
			fakeBin := filepath.Join(home, "fake-bin")
			for _, directory := range []string{filepath.Join(home, ".local", "bin"), fakeBin} {
				if err := os.MkdirAll(directory, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeShimFile(t, filepath.Join(home, ".local", "bin", "pfm"), testCase.pfm)
			tmuxLog := filepath.Join(home, "tmux.log")
			writeShimFile(t, filepath.Join(fakeBin, "tmux"), `#!/bin/sh
printf 'tmux %s TMUX=[%s]\n' "$*" "$TMUX" >> "$SHIM_TMUX_LOG"
exit "${SHIM_TMUX_STATUS:-0}"
`)
			driver := filepath.Join(home, "driver.zsh")
			writeShimFile(t, driver,
				"source "+quoteZsh(embeddedShimPath(t))+"\n"+
					testCase.prelude+"\n"+
					"pfm\n"+
					"print -r -- SHELL-CAME-BACK\n",
			)
			command, err := testjail.PTYCommand(zsh, "-fi", driver)
			if err != nil {
				t.Fatal(err)
			}
			command.Env = append(
				os.Environ(),
				"HOME="+home,
				"PATH="+filepath.Join(home, ".local", "bin")+":"+fakeBin+":"+os.Getenv("PATH"),
				"TMUX=",
				"HERDR_ENV=",
				"TERM=dumb",
				"SHIM_TMUX_LOG="+tmuxLog,
				"SHIM_TMUX_STATUS="+testCase.status,
				"SHIM_CLOSE_ANSWER="+testCase.answer,
			)
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("drive interactive picker: %v: %s", err, output)
			}
			tmuxCalls, readErr := os.ReadFile(tmuxLog)
			if readErr != nil && !os.IsNotExist(readErr) {
				t.Fatalf("read tmux log: %v", readErr)
			}
			if got := string(tmuxCalls); got != testCase.wantTmux {
				t.Fatalf("tmux log = %q, want %q (output %q)", got, testCase.wantTmux, output)
			}
			if got := strings.Contains(string(output), "SHELL-CAME-BACK"); got != testCase.wantShell {
				t.Fatalf(
					"shell survived=%v, want %v: the picker's terminal stayed at a prompt after its chat ended: %q",
					got, testCase.wantShell, output,
				)
			}
		})
	}
}

// fakeExitClosePFM opens a fake pfm: it answers `pfm internal exit-close`
// with $SHIM_CLOSE_ANSWER (0 closes, anything else keeps the shell) and logs
// the question to $HOME/exit-close.log; every other call falls through to the
// rest of the script.
const fakeExitClosePFM = `#!/bin/sh
if [ "$1 $2" = "internal exit-close" ]; then
  printf '%s\n' "$*" >> "$HOME/exit-close.log"
  exit "${SHIM_CLOSE_ANSWER:-1}"
fi
`

// exitCloseAsked is every question the shim put to fakeExitClosePFM, or "".
func exitCloseAsked(t *testing.T, home string) string {
	t.Helper()
	asked, err := os.ReadFile(filepath.Join(home, "exit-close.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read the exit-close log: %v", err)
	}
	return string(asked)
}

// fakeShellReporterPFM logs every `pfm internal herdr-shell` call, one argv
// element per bracket, the shell's own pid as [PID] and the shell clock after
// --at as [AT] when it is one.
const fakeShellReporterPFM = `#!/bin/sh
[ "$1 $2" = "internal herdr-shell" ] || exit 0
shift 2
line= previous=
for arg; do
  if [ "$arg" = "$FAKE_SHELL_PID" ]; then arg=PID; fi
  if [ "$previous" = --at ] && printf '%s' "$arg" | grep -Eq '^[0-9]+\.[0-9]+$'; then arg=AT; fi
  line="$line[$arg]"
  previous=$arg
done
printf '%s\n' "$line" >> "$FAKE_PFM_LOG"
if [ -n "$FAKE_PFM_GATE" ]; then exec 3<>"$FAKE_PFM_GATE"; echo >&3; fi
`

// A plain shell in a Herdr pane hands a command that ran at least the
// threshold to pfm when it finishes: the command, its exit status and its
// duration, under the shell's pid; the next command releases it. A pfm chat's
// tmux pane, an opt-out, a short command and a shell outside Herdr hand
// nothing.
func TestHerdrShellReporterHandsAFinishedLongCommandToPFM(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	const reported = "[done][--pid][PID][--at][AT][--command][make test][--exit][3][--seconds][0]\n" +
		"[release][--pid][PID][--at][AT]\n"
	// state is the shell's own record, read synchronously before the next
	// command: whether the hook is installed and whether the finished command
	// was handed over, so a case that hands nothing needs no wait.
	for name, test := range map[string]struct {
		environ []string
		want    string
		state   string
		// exits ends the shell after the report instead of starting a next
		// command: a nested zsh left by Ctrl-D runs no preexec.
		exits bool
	}{
		"long command reports done, next command releases": {want: reported, state: "hooked=1 reported=1"},
		"long command reports done, the shell's exit releases": {
			want: reported, state: "hooked=1 reported=1", exits: true,
		},
		"short command reports nothing": {
			environ: []string{"PFM_HERDR_LONG_COMMAND_SECS=100"}, state: "hooked=1 reported=",
		},
		"a threshold that is no number is the default": {
			environ: []string{"PFM_HERDR_LONG_COMMAND_SECS=junk"}, state: "hooked=1 reported=",
		},
		"opt-out reports nothing": {environ: []string{"PFM_HERDR_SHELL_REPORT=0"}, state: "hooked=1 reported="},
		"a pfm chat's tmux pane reports nothing": {
			environ: []string{"TMUX=/tmp/tmux-1/cc-1,1,0"}, state: "hooked=0",
		},
		"outside Herdr reports nothing": {environ: []string{"HERDR_ENV="}, state: "hooked=0"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			binDir := filepath.Join(home, ".local", "bin")
			if err := os.MkdirAll(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeShimFile(t, filepath.Join(binDir, "pfm"), fakeShellReporterPFM)
			log := filepath.Join(home, "pfm.log")
			// The fake pfm writes one line here after each logged call; the driver reads one to know its report landed.
			gate := filepath.Join(home, "pfm.gate")
			if err := syscall.Mkfifo(gate, 0o600); err != nil {
				t.Fatal(err)
			}
			// The driver plays one long command, waits for its report (handed
			// over in the background), then starts the next command or exits.
			script := "source " + quoteZsh(embeddedShimPath(t)) + "\n" +
				"export FAKE_SHELL_PID=$$\n" +
				"exec {gate}<>$FAKE_PFM_GATE\n" +
				"state=\"hooked=$+functions[_pfm_herdr_precmd]\"\n" +
				"if (( $+functions[_pfm_herdr_precmd] )); then\n" +
				"  _pfm_herdr_preexec 'make test'; (exit 3); _pfm_herdr_precmd\n" +
				"  state+=\" reported=$_pfm_herdr_reported\"\n" +
				"  [[ -z $_pfm_herdr_reported ]] || read -r -u $gate\n" +
				"fi\n" +
				"print -r -- \"STATE[$state]\"\n"
			if !test.exits {
				script += "(( ! $+functions[_pfm_herdr_preexec] )) || _pfm_herdr_preexec 'ls'\n"
			}
			environ := append([]string{
				"HERDR_ENV=1", "TMUX=", "PFM_HERDR_LONG_COMMAND_SECS=0", "PFM_HERDR_SHELL_REPORT=",
				"FAKE_PFM_LOG=" + log, "FAKE_PFM_GATE=" + gate,
			}, test.environ...)
			command := jailedZshCommand(zsh, script, home, environ...)
			command.Args = append([]string{command.Args[0], "-i"}, command.Args[1:]...)
			guarded := exec.CommandContext(testwait.Context(t), command.Path)
			guarded.Args, guarded.Env = command.Args, command.Env
			output, err := guarded.CombinedOutput()
			if err != nil {
				t.Fatalf("driver: %v: %s", err, output)
			}
			if !strings.Contains(string(output), "STATE["+test.state+"]") {
				t.Fatalf("shell state: %s\nwant STATE[%s]", output, test.state)
			}
			got := ""
			testwait.Until(t, "the pfm herdr-shell calls reached the log", func() (bool, string) {
				content, _ := os.ReadFile(log)
				// The shell counts whole clock seconds, so an instant command that
				// straddles a second boundary reports 1: both readings are correct.
				got = strings.ReplaceAll(string(content), "[--seconds][1]", "[--seconds][0]")
				return got == test.want, got
			})
			if got != test.want {
				t.Fatalf("pfm herdr-shell calls:\n%s\nwant:\n%s", got, test.want)
			}
		})
	}
}

// Typed Codex launches use the same config/env door as cx, never a raw fallback.
func TestCodexShimUsesManagedLaunch(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	writeShimFile(
		t,
		filepath.Join(bin, "pfm"),
		"#!/bin/sh\n[ \"$1 $2\" = 'internal codex-launch' ] || exit 64\nshift 2\nprintf 'argv='\nfor arg in \"$@\"; do printf '%s|' \"$arg\"; done\nprintf '\\n'\n",
	)
	command := jailedZshCommand(zsh, "source "+quoteZsh(embeddedShimPath(t))+"\ncodex resume --last\n", home)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("managed launch %v: %s", err, output)
	}
	if strings.TrimSpace(string(output)) != "argv=resume|--last|" {
		t.Fatalf("managed launch args: %s", output)
	}
}
