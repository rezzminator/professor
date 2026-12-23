//go:build jail

package picker

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/ui"
)

// createDeadSocket fabricates a real orphaned unix socket special file: a
// listener bound then closed without unlinking, so a live tmux client hangs
// nothing but still fails to connect — the fixture the gather package's own
// jail tests use to raise a tmux probe warning deterministically
// (internal/gather/tmux_jail_test.go:createCorpseSocket does the same thing
// for the same reason; duplicated here rather than exported across a
// package boundary a test-only helper has no other reason to cross).
func createDeadSocket(t *testing.T, path string) {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("create dead socket %q: %v", path, err)
	}
	listener.SetUnlinkOnClose(false)
	if err := listener.Close(); err != nil {
		t.Fatalf("close dead socket %q: %v", path, err)
	}
}

// stubFailingTmux puts a tmux on PATH that fails the way a REAL anomaly does —
// not "no server running", which is now the ordinary end of a chat and stays
// silent, but a failure an operator has to see.
func stubFailingTmux(t *testing.T, root string) {
	t.Helper()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatalf("create stub bin dir: %v", err)
	}
	stub := "#!/bin/sh\necho 'tmux: connect failed: permission denied' >&2\nexit 1\n"
	if err := testjail.WriteExecutable(filepath.Join(binDir, "tmux"), []byte(stub), 0o700); err != nil {
		t.Fatalf("write tmux stub: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestInteractiveRefreshBuffersGatherWarningsUntilFlushed is BUG 4's
// red-first fixture: ls_pipeline.go used to write a tmux probe warning straight
// to stderr from the fleet gather (now fleet.Gather, the loop over
// live.Warnings) regardless of who called it — including the background
// refresh goroutine streamFleetRefreshesWith runs WHILE the interactive
// picker owns the tty (runLS starts it right before Pick). That write
// corrupts Bubble Tea's alt-screen frame. The fix threads a warn callback
// through instead of the direct write: the interactive path buffers, the
// plain/tsv/check/one-shot paths keep printing immediately.
func TestInteractiveRefreshBuffersGatherWarningsUntilFlushed(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	root := jailTest(t)
	tmuxDir := filepath.Join(root, "tmux")
	const socketName = "cc-dead-1-2-3"
	// Something listens, or the probe reads the socket as dead without asking tmux.
	listener, err := net.Listen("unix", filepath.Join(tmuxDir, socketName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	// A socket with no server behind it is swept in SILENCE now, so it can no
	// longer be the warning this test buffers. Stand in a tmux that fails for a
	// reason worth reading instead — the anomaly class buffering exists for.
	stubFailingTmux(t, root)

	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()

	// The interactive path: streamFleetRefreshesWith is exactly what runLS
	// starts in the background while BubblePicker.Pick owns the terminal.
	var warnings bufferedWarnings
	var interactiveStderr bytes.Buffer
	updates := make(chan ui.Snapshot, 4)
	refreshContext, cancelRefresh := context.WithCancel(context.Background())
	go streamFleetRefreshesWith(
		refreshContext,
		database,
		scanRequest{},
		warnings.add,
		&interactiveStderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) {
				return &immediateIndexRunner{}, nil
			},
		},
	)
	for {
		snapshot, ok := <-updates
		if !ok {
			t.Fatalf("interactive refresh stream ended early: %s", interactiveStderr.String())
		}
		if !snapshot.Refreshing {
			break
		}
	}
	cancelRefresh()
	for range updates {
	}
	if interactiveStderr.Len() != 0 {
		t.Fatalf(
			"interactive refresh wrote to stderr before the picker released the terminal: %q",
			interactiveStderr.String(),
		)
	}
	warnings.flush(&interactiveStderr)
	if got := interactiveStderr.String(); !strings.Contains(got, "tmux probe warning: "+socketName) {
		t.Fatalf("flush did not emit the buffered warning: %q", got)
	}

	// The plain/tsv/check/one-shot path: scanFleet must keep printing
	// immediately — buffering is specific to the interactive picker owning a
	// real tty, not a blanket behavior change.
	var directStderr bytes.Buffer
	if _, err := scanFleet(
		context.Background(),
		database,
		scanRequest{},
		&directStderr,
	); err != nil {
		t.Fatal(err)
	}
	if got := directStderr.String(); !strings.Contains(got, "tmux probe warning: "+socketName) {
		t.Fatalf("scanFleet stopped printing immediately: %q", got)
	}
}

// A successfully captured Codex pane can transiently show footer text instead
// of an indexed thread name. That is unresolved screen state, not a failed
// probe: it must neither corrupt the active frame nor print on picker close.
func TestInteractiveRefreshKeepsUnresolvedCodexNamesSilent(t *testing.T) {
	testjail.TmuxServer(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	root := jailTest(t)
	tmuxDir := filepath.Join(root, "tmux-"+strconv.Itoa(os.Getuid()))
	t.Setenv("PFM_TMUX_DIR", tmuxDir)
	const socket = "cx-1800000004-1-1"
	startCodexStatusPane(t, root, socket, `  STALE_NAME · /work/example · Full Access\n`)

	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := database.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()

	var warnings bufferedWarnings
	var interactiveStderr bytes.Buffer
	updates := make(chan ui.Snapshot, 4)
	refreshContext, cancelRefresh := context.WithCancel(context.Background())
	go streamFleetRefreshesWith(
		refreshContext,
		database,
		scanRequest{},
		warnings.add,
		&interactiveStderr,
		updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) {
				return &immediateIndexRunner{}, nil
			},
		},
	)
	for {
		snapshot, ok := <-updates
		if !ok {
			t.Fatalf("interactive refresh stream ended early: %s", interactiveStderr.String())
		}
		if !snapshot.Refreshing {
			break
		}
	}
	cancelRefresh()
	for range updates {
	}
	if interactiveStderr.Len() != 0 {
		t.Fatalf(
			"Codex reconcile wrote to stderr before the picker released the terminal: %q",
			interactiveStderr.String(),
		)
	}
	warnings.flush(&interactiveStderr)
	if got := interactiveStderr.String(); got != "" {
		t.Fatalf("unresolved Codex screen state printed on picker close: %q", got)
	}
}

func TestBufferedWarningsDeduplicateRepeatedRefreshFailures(t *testing.T) {
	var warnings bufferedWarnings
	warnings.add("same failure")
	warnings.add("same failure")

	var output bytes.Buffer
	warnings.flush(&output)
	if got, want := output.String(), "pfm: tmux probe warning: same failure\n"; got != want {
		t.Fatalf("flushed warnings = %q, want %q", got, want)
	}
}

func TestBufferedWarningsHoldRawRefreshErrors(t *testing.T) {
	var warnings bufferedWarnings
	raw := []byte("pfm refresh workbenches: workbench cache /x/workbenches.json: read: permission denied\n")
	for range 2 {
		if n, err := warnings.Write(raw); n != len(raw) || err != nil {
			t.Fatalf("Write = %d, %v; want %d, nil", n, err, len(raw))
		}
	}
	warnings.add("socket cc-3 did not answer")
	var out bytes.Buffer
	warnings.flush(&out)
	want := string(raw) + "pfm: tmux probe warning: socket cc-3 did not answer\n"
	otherOrder := "pfm: tmux probe warning: socket cc-3 did not answer\n" + string(raw)
	if got := out.String(); got != want && got != otherOrder {
		t.Fatalf("flush = %q; want the raw error verbatim and the probe warning once", got)
	}
	out.Reset()
	warnings.flush(&out)
	if got := out.String(); got != "" {
		t.Fatalf("second flush = %q; want an empty drained buffer", got)
	}
}

func TestInteractiveRefreshBuffersStreamErrorsUntilFlushed(t *testing.T) {
	_, _, database, _ := pickerWorkbenchFixture(t)
	var warnings bufferedWarnings
	var terminal bytes.Buffer
	updates := make(chan ui.Snapshot, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A failed opening pass no longer ends the stream: it publishes the failure
	// for the picker's stale marker and keeps retrying, so the test waits for
	// that failure and then stops the stream the way the picker's exit does.
	go streamFleetRefreshesWith(ctx, database, scanRequest{}, warnings.add, &warnings, updates,
		refreshDependencies{
			newIndexer: func(*store.Store) (indexRunner, error) {
				return nil, errors.New("index unavailable")
			},
		},
	)
	for snapshot := range updates {
		if snapshot.RefreshFailure != nil {
			if snapshot.RefreshFailure.Stage != "index" ||
				!strings.Contains(snapshot.RefreshFailure.Err, "index unavailable") {
				t.Fatalf("failure = %#v, want the index stage and its error", snapshot.RefreshFailure)
			}
			break
		}
	}
	cancel()
	for range updates {
	}
	warnings.flush(&terminal)
	if got, want := terminal.String(), "pfm refresh index: index unavailable\n"; got != want {
		t.Fatalf("terminal after picker exit = %q, want %q", got, want)
	}
	terminal.Reset()
	warnings.flush(&terminal)
	if got := terminal.String(); got != "" {
		t.Fatalf("second flush = %q; want no repeated error", got)
	}
}
