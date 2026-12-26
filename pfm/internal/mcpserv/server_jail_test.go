//go:build jail

package mcpserv

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

func TestMCPHandshakeAndAllToolsOverJailedStdio(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	jail := newStdioJail(t)
	binary := buildFleetBinary(t)
	command := exec.Command(
		binary,
		"--config",
		writeEnabledMCPConfig(t, jail.root),
		"mcp",
		"serve",
		"--stdio",
		"--family",
		"chat",
	)
	command.Env = append(jail.environment(), "CROSSCHAT_BIN=") // the installed one, which the jailed home lacks
	var serverStderr bytes.Buffer
	command.Stderr = &serverStderr
	client := mcp.NewClient(&mcp.Implementation{
		Name:    "stdio-test",
		Version: "test",
	}, nil)
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	session, err := client.Connect(ctx, &mcp.CommandTransport{
		Command:           command,
		TerminateDuration: 2 * time.Second,
	}, nil)
	if err != nil {
		t.Fatalf("stdio handshake: %v\nstderr:\n%s", err, serverStderr.String())
	}
	defer func() {
		if err := session.Close(); err != nil {
			t.Errorf("close session: %v", err)
		}
	}()

	var toolNames []string
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		toolNames = append(toolNames, tool.Name)
	}
	sort.Strings(toolNames)
	wantTools := ToolNames()
	sort.Strings(wantTools)
	if !reflect.DeepEqual(toolNames, wantTools) {
		t.Fatalf("tools = %q, want %q", toolNames, wantTools)
	}

	// The verbs on crosschat answer from the binary the server finds, or name how to install it.
	absent := filepath.Join(jail.home, ".local", "share", "crosschat", "bin", "crosschat")
	unusable := "crosschat is not usable at " + absent + ": stat " + absent + ": no such file or directory — " +
		"install it with `make -C pfm host-install` in the Professor clone"
	for _, call := range []struct {
		params mcp.CallToolParams
		want   string
	}{
		{mcp.CallToolParams{Name: "capture", Arguments: CaptureInput{Target: "alpha"}}, "capture: " + unusable},
		{mcp.CallToolParams{Name: "resolve", Arguments: ResolveInput{Kind: "label", Name: "alpha"}}, unusable},
	} {
		missing, err := session.CallTool(ctx, &call.params)
		if err != nil {
			t.Fatal(err)
		}
		if text := missing.Content[0].(*mcp.TextContent).Text; !missing.IsError || text != call.want {
			t.Errorf(
				"%s with no crosschat = %q (error %v), want %q",
				call.params.Name,
				text,
				missing.IsError,
				call.want,
			)
		}
	}
}

func newStdioJail(t *testing.T) *stdioJail {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "ccfm")
	if err != nil {
		t.Fatal(err)
	}
	// macOS's /tmp is a link to /private/tmp, and tmux names its socket by the resolved path: a chat's
	// TMUX then disagrees with the fleet row built from the jail's path unless the root is canonical.
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	jail := &stdioJail{
		root:            root,
		home:            filepath.Join(root, "h"),
		claude:          filepath.Join(root, "c"),
		codex:           filepath.Join(root, "x"),
		sid:             filepath.Join(root, "s"),
		proc:            filepath.Join(root, "p"),
		tmuxBase:        filepath.Join(root, "t"),
		database:        filepath.Join(root, "d", "pfm-cache.db"),
		socket:          "cc-1700000000-1-1",
		session:         "fixture-session",
		selectorSocket:  "cc-1700000001-1-2",
		selectorSession: "selector-session",
		busySocket:      "cc-1700000002-1-3",
		busySession:     "busy-session",
		codexSocket:     "cx-1700000003-1-4",
		codexSession:    "codex-draft-session",
	}
	jail.tmuxDir = filepath.Join(
		jail.tmuxBase,
		"tmux-"+strconv.Itoa(os.Getuid()),
	)
	project := filepath.Join(jail.claude, "project")
	for _, directory := range []string{
		jail.home,
		project,
		jail.codex,
		jail.sid,
		jail.proc,
		jail.tmuxDir,
		filepath.Dir(jail.database),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	jail.transcript = filepath.Join(project, "fixture.jsonl")
	writeJSONL(t, jail.transcript, []any{
		map[string]any{
			"type":        "custom-title",
			"customTitle": "Fixture Chat",
		},
		map[string]any{
			"type": "user", "cwd": "/work/fixture",
			"message": map[string]any{"content": "secret middle prompt"},
		},
		map[string]any{
			"type": "assistant",
			"message": map[string]any{"content": []any{
				map[string]any{"type": "text", "text": "Assistant visible"},
				map[string]any{"type": "tool_result", "content": "killed tool"},
			}},
		},
		map[string]any{
			"type": "user", "cwd": "/work/fixture",
			"message": map[string]any{"content": "[Request interrupted by user]"},
		},
		map[string]any{
			"type": "user", "cwd": "/work/fixture",
			"message": map[string]any{"content": "Final prompt"},
		},
	})
	uiPath := filepath.Join(root, "ui.py")
	ui := `import os, sys, tty
tty.setraw(0)
mode = sys.argv[1]
label = sys.argv[2]
marker = sys.argv[3]
initial = sys.argv[4]
sys.stdout.write("🔖 " + label + " │ 🥇\n")
if mode == "selector":
    sys.stdout.write("❯ 1. Allow\n  2. Deny\n")
elif mode == "busy":
    sys.stdout.write("Working (2s · 9 tokens)\n" + marker + " ")
else:
    sys.stdout.write(marker + " " + initial)
sys.stdout.flush()
buf = bytearray(initial.encode("utf-8"))
while True:
    ch = os.read(0, 1)
    if not ch:
        break
    if mode == "selector":
        sys.stdout.write("\nMISTYPED:" + repr(ch) + "\n")
        sys.stdout.flush()
        continue
    if mode == "busy" and ch == b"\x13":
        sys.stdout.write("\nCONTROL-S-ERROR\n")
        sys.stdout.flush()
        continue
    if ch == b"\x13":
        if marker == "❯":
            buf.clear()
            sys.stdout.write("\r\x1b[2K" + marker + " ")
            sys.stdout.flush()
    elif ch in (b"\r", b"\n"):
        if buf:
            text = bytes(buf).decode("utf-8", "replace")
            if mode == "busy":
                sys.stdout.write("\nQUEUED:" + text + "\nPress up to edit queued messages\n" + marker + " ")
            else:
                sys.stdout.write("\nUSER:" + text + "\n" + marker + " ")
            sys.stdout.flush()
            buf.clear()
    elif ch == b"\x1b":
        buf.clear()
        sys.stdout.write("\r\x1b[2K" + marker + " ")
        sys.stdout.flush()
    else:
        buf.extend(ch)
        sys.stdout.buffer.write(ch)
        sys.stdout.flush()
`
	if err := testjail.WriteExecutable(uiPath, []byte(ui), 0o700); err != nil {
		t.Fatal(err)
	}
	jail.startUI(t, jail.socket, jail.session, uiPath, "normal", "Fixture Label", "❯", "")
	jail.startUI(
		t,
		jail.selectorSocket,
		jail.selectorSession,
		uiPath,
		"selector",
		"Selector Label",
		"❯",
		"",
	)
	jail.startUI(
		t,
		jail.busySocket,
		jail.busySession,
		uiPath,
		"busy",
		"Busy Label",
		"❯",
		"",
	)
	jail.startUI(
		t,
		jail.codexSocket,
		jail.codexSession,
		uiPath,
		"normal",
		"Codex Draft",
		"›",
		"1. draft",
	)
	paneCommand := exec.Command(
		"tmux",
		"-L", jail.socket,
		"display-message",
		"-p",
		"-t", jail.session,
		"#{pane_id}",
	)
	paneCommand.Env = jail.environment()
	output, err := paneCommand.Output()
	if err != nil {
		t.Fatal(err)
	}
	jail.pane = strings.TrimSpace(string(output))
	if err := os.WriteFile(
		filepath.Join(jail.sid, jail.socket+"."+jail.pane),
		[]byte(jail.transcript),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, socket := range jail.sockets {
			kill := exec.Command("tmux", "-L", socket, "kill-server")
			kill.Env = jail.environment()
			_ = kill.Run()
		}
		_ = os.RemoveAll(root)
	})
	return jail
}

func buildFleetBinary(t *testing.T) string {
	t.Helper()
	fleetBinaryOnce.Do(func() {
		var err error
		fleetBinaryDir, err = os.MkdirTemp(paths.TempRoot(), "pfm-mcpserv-bin-")
		if err != nil {
			fleetBinaryErr = fmt.Errorf("create shared pfm build directory: %w", err)
			return
		}
		// RunInJail moved this package into the jail, so the source is the launch directory's module.
		fleetBinaryPath, fleetBinaryErr = testjail.PFMBinary(testjail.ModuleRoot(), fleetBinaryDir)
	})
	if fleetBinaryErr != nil {
		t.Fatal(fleetBinaryErr)
	}
	return fleetBinaryPath
}

func TestBuildFleetBinaryUsesPrebuiltPFM(t *testing.T) {
	if want := os.Getenv("TEST_EXPECT_FLEET_BINARY"); want != "" {
		if got := buildFleetBinary(t); got != want {
			t.Fatalf("buildFleetBinary() = %q, want prebuilt %q", got, want)
		}
		return
	}
	goDir := t.TempDir()
	if err := testjail.WriteExecutable(filepath.Join(goDir, "go"), []byte("#!/bin/sh\nexit 41\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	prebuilt := filepath.Join(t.TempDir(), "pfm")
	if err := testjail.WriteExecutable(prebuilt, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestBuildFleetBinaryUsesPrebuiltPFM$")
	command.Env = append(os.Environ(),
		"PATH="+goDir, paths.EnvTestPFMBinary+"="+prebuilt, "TEST_EXPECT_FLEET_BINARY="+prebuilt,
	)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("run with prebuilt pfm: %v\n%s", err, output)
	}
	if _, err := os.Stat(prebuilt); err != nil {
		t.Fatalf("mcpserv TestMain removed prebuilt binary %q: %v", prebuilt, err)
	}
}

func writeEnabledMCPConfig(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "mcp-enabled.json")
	if err := os.WriteFile(
		path,
		[]byte(`{"version":1,"self":"studio","mcp":{"servers":{"chat":{"enabled":true}}}}`+"\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	return path
}
