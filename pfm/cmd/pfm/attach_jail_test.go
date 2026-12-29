//go:build jail

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chatrouter"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// TestPFMAttachHelper turns the package test binary into the real CLI for
// subprocess integration tests. Keeping the CLI inside the test process is
// load-bearing for process-table fixtures: TestMain installs the jail's
// package-level seams before run dispatches.
func TestPFMAttachHelper(t *testing.T) {
	if os.Getenv(attachHelperEnv) != "1" {
		t.Skip("pfm attach fixture runs only as a helper process")
	}
	// The helper is the CLI of a jail fixture over a real tmux server.
	testjail.TmuxServer(t)
	showAttachTarget()
	separator := -1
	for index, argument := range os.Args {
		if argument == "--" {
			separator = index
			break
		}
	}
	if separator < 0 {
		os.Exit(97)
	}
	os.Exit(run(os.Args[separator+1:], os.Stdout, os.Stderr))
}

// showAttachTarget puts under this helper's CLI a crosschat whose one chat runs in the jail's one cc- tmux server.
func showAttachTarget() {
	bin := os.Getenv(chatrouter.EnvBin)
	fake := &chatrouter.FakeCrosschat{Answer: func(call chatrouter.FakeCall) chatrouter.FakeAnswer {
		servers, err := filepath.Glob(filepath.Join(os.Getenv("PFM_TMUX_DIR"), "cc-*"))
		if err != nil || len(servers) != 1 {
			return chatrouter.FakeAnswer{
				Exit: 1, Failed: true, Text: fmt.Sprintf("chat servers of the jail = %q (%v), want one", servers, err),
			}
		}
		return showsChat(attachChatID, "tmux:"+servers[0]+":%0")(call)
	}}
	commandRunner = fake.Runner(bin, commandRunner)
}

// attachChatID is the one chat of an attach jail.
const attachChatID = "b1111111-1111-4111-8111-111111111111"

type attachJail struct {
	root       string
	home       string
	tmuxDir    string
	sidDir     string
	transcript string
	env        []string
	shim       string
}

func TestJailedEvalAttachFromPlainAndNestedTmux(t *testing.T) {
	testjail.TmuxServer(t)
	t.Parallel()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh is not installed")
	}
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script(1) is not installed")
	}

	for _, mode := range []string{"plain", "inside-tmux", "bunker"} {
		for _, flow := range []string{"picker", "open"} {
			t.Run("eval/"+mode+"/"+flow, func(t *testing.T) {
				t.Parallel()
				proveJailedAttach(t, "eval", mode, flow)
			})
		}
	}
	for _, mode := range []string{"plain", "inside-tmux"} {
		for _, flow := range []string{"picker", "open"} {
			t.Run("raw/"+mode+"/"+flow, func(t *testing.T) {
				t.Parallel()
				proveJailedAttach(t, "raw", mode, flow)
			})
		}
	}
	t.Run("raw/plain/bare", func(t *testing.T) {
		t.Parallel()
		proveJailedAttach(t, "raw", "plain", "bare")
	})
}

func proveJailedAttach(t *testing.T, protocol, mode, flow string) {
	t.Helper()
	jail := newAttachJail(t)
	index := exec.Command(filepath.Join(jail.home, ".local", "bin", "pfm"), "index", "--full")
	index.Env = jail.env
	if output, err := index.CombinedOutput(); err != nil {
		t.Fatalf("index attach fixture: %v: %s", err, output)
	}
	jail.proveAttach(t, protocol, mode, flow)
}

func newAttachJail(t *testing.T) *attachJail {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "ccf")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove attach jail: %v", err)
		}
	})
	home := filepath.Join(root, "h")
	tmuxDir := filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid()))
	sidDir := filepath.Join(root, "sid")
	claudeRoot := filepath.Join(root, "claude")
	project := filepath.Join(root, "work", "attach-project")
	procRoot := filepath.Join(root, "proc")
	codexHome := filepath.Join(root, "codex")
	for _, directory := range []string{
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, ".claude"),
		tmuxDir,
		sidDir,
		claudeRoot,
		project,
		procRoot,
		codexHome,
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	configPath := filepath.Join(root, "pfm.config.json")
	config := fmt.Sprintf(`{"version":1,"accounts":[{"id":1,"configDir":%q,"claude":{"cache1h":false}}]}`,
		filepath.Join(home, ".claude"))
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	transcriptDir := filepath.Join(claudeRoot, "attach-project")
	if err := os.MkdirAll(transcriptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(transcriptDir, attachChatID+".jsonl")
	content := `{"type":"user","cwd":` + strconv.Quote(project) +
		`,"message":{"content":"JAILATTACH proof"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nexec " + shellQuote(executable) +
		" -test.run '^TestPFMAttachHelper$' -- --config " + shellQuote(configPath) + " \"$@\"\n"
	binary := filepath.Join(home, ".local", "bin", "pfm")
	if err := testjail.WriteExecutable(binary, []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	crosschat := filepath.Join(home, ".local", "bin", "crosschat")
	if err := testjail.WriteExecutable(crosschat, []byte("#!/bin/sh\nexit 97\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".local", "bin") + string(os.PathListSeparator) +
		os.Getenv("PATH")
	env := replaceAttachEnv(os.Environ(), map[string]string{
		attachHelperEnv:   "1",
		chatrouter.EnvBin: crosschat,
		// The fixture's target pane runs sleep rather than Claude, so gather
		// correctly has no 1h birth marker to observe. Match that explicit 5m
		// posture now that the product default is 1h; otherwise the cache gate
		// deliberately forks instead of proving the attach path.
		"HOME":             home,
		"PATH":             path,
		"TERM":             "xterm-256color",
		"TMUX":             "",
		"TMUX_TMPDIR":      root,
		"PFM_HOME":         home,
		"PFM_CACHE_DB":     filepath.Join(root, "pfm-cache.db"),
		"PFM_SID_DIR":      sidDir,
		"PFM_CLAUDE_ROOTS": claudeRoot,
		"PFM_CODEX_ROOT":   codexHome,
		"PFM_TMUX_DIR":     tmuxDir,
		"PFM_PROC_ROOT":    procRoot,
	})
	return &attachJail{
		root:       root,
		home:       home,
		tmuxDir:    tmuxDir,
		sidDir:     sidDir,
		transcript: transcript,
		env:        env,
		shim: filepath.Clean(filepath.Join(
			cwd, "..", "..", "internal", "installer", "assets", "shim", "pfm.zsh",
		)),
	}
}

func (jail *attachJail) proveAttach(
	t *testing.T,
	protocol, mode, flow string,
) {
	t.Helper()
	suffix := strings.NewReplacer("/", "-", "_", "-").Replace(t.Name())
	targetSocket := "cc-" + strconv.FormatInt(time.Now().Unix(), 10) +
		"-" + strconv.Itoa(os.Getpid()) + "-" + strconv.Itoa(len(suffix)+len(mode)+len(flow))
	targetSession := "live-session"
	if output, err := jail.tmux(
		targetSocket,
		"-f", "/dev/null",
		"new-session", "-d",
		"-s", targetSession,
		"-n", "chat",
		testwait.Hold,
	).CombinedOutput(); err != nil {
		t.Fatalf("start target server: %v: %s", err, output)
	}
	t.Cleanup(func() {
		_ = jail.tmux(targetSocket, "kill-server").Run()
	})
	paneOutput, err := jail.tmux(
		targetSocket,
		"list-panes",
		"-F", "#{pane_id}",
	).Output()
	if err != nil {
		t.Fatal(err)
	}
	paneID := strings.TrimSpace(string(paneOutput))
	crumb := filepath.Join(jail.sidDir, targetSocket+"."+paneID)
	if err := os.WriteFile(crumb, []byte(jail.transcript+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Remove(crumb)
	})

	marker := filepath.Join(jail.root, suffix+".done")
	commandText := `pfm chat open ` + attachChatID
	switch flow {
	case "picker":
		commandText = `pfm ls`
	case "bare":
		commandText = `pfm`
	}
	if protocol == "eval" {
		commandText = `eval "$(` + commandText + `)"`
	}
	scriptPath := filepath.Join(jail.root, suffix+".zsh")
	// The nested driver pane blocks reading this FIFO until the test releases it.
	// The test holds the FIFO open read-write, so a release written before the
	// pane opens its read end is still waiting there.
	releasePath := ""
	var releaseFIFO *os.File
	if mode == "inside-tmux" {
		releasePath = filepath.Join(jail.root, suffix+".release")
		if err := syscall.Mkfifo(releasePath, 0o600); err != nil {
			t.Fatal(err)
		}
		var openErr error
		releaseFIFO, openErr = os.OpenFile(releasePath, os.O_RDWR, 0)
		if openErr != nil {
			t.Fatal(openErr)
		}
		t.Cleanup(func() { _ = releaseFIFO.Close() })
	}
	terminalSize := ""
	if mode == "plain" {
		// script(1) opens its PTY at 0x0 when its own stdin is a pipe, and the
		// picker (which paints through /dev/tty, this same PTY) renders an
		// empty frame on a zero-cell screen. A real size makes every frame
		// arrive in command.Stdout, so the live row can be waited on.
		terminalSize = "stty rows 30 columns 120 || exit 96\n"
	}
	script := "#!/usr/bin/env zsh\n" + terminalSize +
		"source " + shellQuote(jail.shim) + " || exit 97\n" +
		commandText + "\nprint -r -- attached > " + shellQuote(marker) + "\n"
	if releasePath != "" {
		// The command may have handed a client to the target server while the
		// outer shell is already ready to exit. Keep this non-bunker driver
		// pane alive until the parent has observed and detached that client;
		// cleanup writes the same release file before killing the server.
		script += "read -r _ < " + shellQuote(releasePath) + "\n"
	}
	if err := testjail.WriteExecutable(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	var command *exec.Cmd
	var input io.WriteCloser
	var output synchronizedBuffer
	driverSocket := ""
	if mode == "plain" {
		command, err = testjail.PTYCommand(scriptPath)
		if err != nil {
			t.Fatal(err)
		}
		command.Env = jail.env
		input, err = command.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		command.Stdout = &output
		command.Stderr = &output
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if command.Process != nil {
				_ = command.Process.Kill()
			}
		})
	} else {
		if mode == "bunker" {
			driverSocket = "vsct"
		} else {
			driverSocket = "driver-" + strconv.Itoa(os.Getpid()) + "-" +
				strconv.Itoa(len(suffix)+len(flow))
		}
		driver := exec.Command(
			"tmux",
			"-L", driverSocket,
			"-f", "/dev/null",
			"new-session", "-d",
			"-s", "driver",
			scriptPath,
		)
		driver.Env = jail.env
		if output, err := driver.CombinedOutput(); err != nil {
			t.Fatalf("start nested driver: %v: %s", err, output)
		}
		t.Cleanup(func() {
			if releasePath != "" {
				_, _ = releaseFIFO.WriteString("cleanup\n")
			}
			_ = jail.tmux(driverSocket, "kill-server").Run()
		})
	}

	if flow == "picker" || flow == "bare" {
		// The picker paints cached resume state first, then promotes the row to
		// live after async gather. Under a parallel full-suite stress run the
		// gather goroutine can be CPU-starved; this functional proof must not
		// press Enter while the deliberately stale first frame is still shown.
		if mode == "plain" {
			// The picker's /dev/tty is script(1)'s PTY, so its frames reach
			// command.Stdout as a diff stream of escape sequences; a line
			// cannot be read back from it, but a glyph can. ● is
			// ui.rowMarker's glyph for a live row only — the stale first
			// frame paints the transcript as ↻ — and this jail holds exactly
			// one chat, JAILATTACH, so ● in the stream means its live row was
			// painted, after the model applied the gather's refresh. Keys
			// typed from here are read after that refresh.
			testwait.Until(t, "plain picker to paint the JAILATTACH row live (● on the PTY)", func() (bool, string) {
				painted := output.String()
				return strings.Contains(painted, "JAILATTACH") && strings.Contains(painted, "●"),
					"output: " + painted
			})
		} else {
			testwait.Until(t, mode+" picker to paint the target row", func() (bool, string) {
				capture := jail.tmux(driverSocket, "capture-pane", "-p", "-t", "driver:0.0")
				captured, captureErr := capture.Output()
				if captureErr != nil {
					return false, captureErr.Error()
				}
				return strings.Contains(string(captured), "JAILATTACH"), string(captured)
			})
		}
		if mode == "plain" {
			if _, err := io.WriteString(input, "JAILATTACH\r"); err != nil {
				t.Fatalf("drive plain picker: %v", err)
			}
		} else {
			send := jail.tmux(
				driverSocket,
				"send-keys", "-t", "driver:0.0",
				"JAILATTACH",
			)
			if output, err := send.CombinedOutput(); err != nil {
				t.Fatalf("drive nested picker filter: %v: %s", err, output)
			}
			// Enter must never land on the picker's stale first frame:
			// scanFleetCached (internal/picker/pipeline.go) paints the transcript
			// as a ↻ Resume row before the async gather promotes it, and every
			// one of "fleet 1 " (the filtered row count), "JAILATTACH" and
			// "›" (the cursor) is already true on THAT stale frame — none of
			// the three distinguishes it from the live one. Only the row's own
			// live glyph ● (ui.rowMarker) does, so poll for it on the SAME line
			// as the selected JAILATTACH row rather than trusting the filtered
			// count or the cursor alone.
			testwait.Until(t, "nested picker row for JAILATTACH to promote to live", func() (bool, string) {
				capture := jail.tmux(driverSocket, "capture-pane", "-p", "-t", "driver:0.0")
				captured, captureErr := capture.Output()
				if captureErr != nil {
					return false, captureErr.Error()
				}
				frame := string(captured)
				for _, line := range strings.Split(frame, "\n") {
					if strings.Contains(line, "JAILATTACH") &&
						strings.Contains(line, "›") &&
						strings.Contains(line, "●") {
						return true, frame
					}
				}
				return false, "last frame: " + frame
			})
			send = jail.tmux(
				driverSocket,
				"send-keys", "-t", "driver:0.0",
				"Enter",
			)
			if output, err := send.CombinedOutput(); err != nil {
				t.Fatalf("drive nested picker enter: %v: %s", err, output)
			}
		}
	}

	var sessions string
	testwait.Until(t, "a client of the target server", func() (bool, string) {
		output, listErr := jail.tmux(
			targetSocket,
			"list-clients",
			"-F", "#{client_session}",
		).Output()
		if listErr != nil {
			return false, listErr.Error()
		}
		sessions = strings.TrimSpace(string(output))
		return sessions != "", "no client yet"
	})
	if sessions != targetSession {
		if mode != "plain" {
			captured, captureErr := jail.tmux(driverSocket, "capture-pane", "-p", "-t", "driver:0.0").CombinedOutput()
			t.Logf("attach timeout driver pane (err=%v): %q", captureErr, string(captured))
		}
		t.Fatalf(
			"%s/%s did not switch client to target session: got %q",
			mode,
			flow,
			sessions,
		)
	}
	if output, err := jail.tmux(targetSocket, "detach-client", "-a").CombinedOutput(); err != nil {
		t.Fatalf("detach proof client: %v: %s", err, output)
	}
	if output, err := jail.tmux(targetSocket, "detach-client").CombinedOutput(); err != nil {
		t.Fatalf("detach final proof client: %v: %s", err, output)
	}
	if releasePath != "" {
		if _, err := releaseFIFO.WriteString("released\n"); err != nil {
			t.Fatalf("release nested driver: %v", err)
		}
	}
	if command != nil {
		wait := make(chan error, 1)
		go func() {
			wait <- command.Wait()
		}()
		if err, _ := testwait.Receive(t, "plain shell to return after detach", wait); err != nil {
			t.Fatalf("plain shell ended with error: %v", err)
		}
	}
	waitForAttachFile(t, marker, fmt.Sprintf("%s/%s/%s command to return to its shell", protocol, mode, flow))
	t.Logf(
		"ATTACH protocol=%s mode=%s flow=%s client_session=%s command_returned=true",
		protocol,
		mode,
		flow,
		sessions,
	)
}

func (jail *attachJail) tmux(socket string, arguments ...string) *exec.Cmd {
	args := []string{"-L", socket}
	args = append(args, arguments...)
	command := exec.Command("tmux", args...)
	command.Env = jail.env
	return command
}

func waitForAttachFile(t *testing.T, path, condition string) {
	t.Helper()
	testwait.Until(t, condition, func() (bool, string) {
		// A shell redirection creates the marker before echo/print writes its
		// payload. Waiting only for existence races the following ReadFile and
		// can observe an empty marker under full-suite load.
		info, err := os.Stat(path)
		if err != nil {
			return false, err.Error()
		}
		return info.Size() > 0, path + " is empty"
	})
}

func replaceAttachEnv(environment []string, replacements map[string]string) []string {
	result := make([]string, 0, len(environment)+len(replacements))
	for _, entry := range environment {
		key, _, found := strings.Cut(entry, "=")
		if _, replace := replacements[key]; found && replace {
			continue
		}
		result = append(result, entry)
	}
	for key, value := range replacements {
		result = append(result, key+"="+value)
	}
	return result
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
