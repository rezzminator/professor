//go:build jail

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	pfmchat "github.com/rezzminator/professor/pfm/internal/chat"
	"github.com/rezzminator/professor/pfm/internal/clock"
	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/mockengine/control"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
)

// The seat harness of a jail test that needs a mock Claude on a real tmux server.

var (
	ladderMockOnce sync.Once
	ladderMock     string
	ladderMockErr  error
)

func newWatchLadder(t *testing.T) *watchLadder {
	t.Helper()
	jail := newRunJail(t)
	ladderMockOnce.Do(func() {
		dir := testBinaryDir
		if dir == "" {
			dir, ladderMockErr = os.MkdirTemp(paths.TempRoot(), "pfm-ladder-mock-")
			if ladderMockErr != nil {
				return
			}
		}
		ladderMock, ladderMockErr = testjail.MockEngineBinary(filepath.Join("..", ".."), dir)
	})
	if ladderMockErr != nil {
		t.Fatalf("build mock-engine: %v", ladderMockErr)
	}
	claude := filepath.Join(jail.binDir, "claude")
	if err := os.Remove(claude); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ladderMock, claude); err != nil {
		t.Fatal(err)
	}
	ladder := &watchLadder{
		t:         t,
		jail:      jail,
		clock:     newLadderTime(),
		configDir: filepath.Join(jail.root, "cc"),
		scenario:  filepath.Join(jail.root, "scenario.json"),
		tmux:      &ladderTmux{probes: clock.NewFake(time.Unix(0, 0))},
	}
	for _, directory := range []string{
		filepath.Join(ladder.configDir, "projects"), filepath.Join(jail.root, "holds"), filepath.Join(jail.root, "control"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	scenario, err := json.Marshal(map[string]any{
		"jail": map[string]string{
			"sid_dir":   filepath.Join(jail.root, "sid"),
			"proc_root": filepath.Join(jail.root, "proc"),
		},
		"model":   "claude-fixture",
		"pane":    map[string]string{"busy": "Working (1s · esc to interrupt) · esc interrupt"},
		"control": ladder.controlPath(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ladder.scenario, scenario, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PFM_CLAUDE_ROOTS", filepath.Join(ladder.configDir, "projects"))
	t.Cleanup(func() { jail.killSockets(t) })
	return ladder
}

// newLadderTime is a ladder's time: a fake clock every watch of the ladder
// polls on and every transcript of it is pinned to, so a second a watch prints
// is true by construction, never the wall clock's. It starts on a whole minute
// just behind the wall clock, so each poll timer is due a whole poll later and
// the transcripts stay inside the fleet scan's recency caps, which are real.
func newLadderTime() *clock.Fake { return clock.NewFake(time.Unix(time.Now().Unix()/60*60, 0)) }

// watchLadder is one run jail holding mock Claude seats, on its own time.
type watchLadder struct {
	t         *testing.T
	jail      *runJail
	clock     *clock.Fake
	configDir string
	scenario  string
	seats     int
	replies   int
	// tmux is the client every watch of the ladder reaches its real servers through.
	tmux *ladderTmux
}

// ladderTmux runs the real tmux for a ladder's watches. A watch's probe bound is timed on probes,
// which nothing advances for a server that answers, so a healthy probe never times out on a slow
// machine; a client of the frozen server is started and its bound passed at once, since it can
// never answer.
type ladderTmux struct {
	deps.RealRunner
	probes *clock.Fake
	mu     sync.Mutex
	frozen string // the SIGSTOPped server's socket path, "" for none
}

func (client *ladderTmux) Run(ctx context.Context, argv []string, opts deps.RunOptions) (deps.RunResult, error) {
	client.mu.Lock()
	frozen := client.frozen != "" && slices.Contains(argv, client.frozen)
	client.mu.Unlock()
	if !frozen {
		return client.RealRunner.Run(ctx, argv, opts)
	}
	type answer struct {
		result deps.RunResult
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		result, err := client.RealRunner.Run(ctx, argv, opts)
		answered <- answer{result, err}
	}()
	client.probes.Advance(gather.ProbeTimeout)
	got := <-answered
	return got.result, got.err
}

type ladderSeat struct {
	// stamps are the row stamps restamp has given out.
	stamps     map[string]bool
	ladder     *watchLadder
	name       string
	socket     string
	sid        string
	cwd        string
	transcript string
	pid        int // the seat's tmux server
	enginePID  int // the mock engine running in its pane
}

// start brings up one mock Claude seat titled name and waits until the fleet
// lists it live.
func (ladder *watchLadder) start(name string) *ladderSeat {
	t := ladder.t
	t.Helper()
	ladder.seats++
	seat := &ladderSeat{
		ladder: ladder,
		stamps: map[string]bool{},
		name:   name,
		// A spawn-shaped socket name, so the seat's crumbs are honored and
		// the fleet finds it the way it finds a chat pfm started.
		socket: fmt.Sprintf("cc-1700000000-%d-1", ladder.seats),
		sid:    fmt.Sprintf("c1a00000-0000-4000-8000-%012d", ladder.seats),
	}
	seat.cwd = filepath.Join(ladder.jail.root, "work", seat.socket)
	project := filepath.Join(ladder.configDir, "projects", strings.NewReplacer("/", "-", ".", "-").Replace(seat.cwd))
	for _, directory := range []string{seat.cwd, project} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	seat.transcript = filepath.Join(project, seat.sid+".jsonl")
	stamp := ladder.clock.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	records := []map[string]any{
		{"type": "custom-title", "customTitle": name, "sessionId": seat.sid},
		{
			"type": "user", "uuid": seat.sid[:8] + "-u", "sessionId": seat.sid, "timestamp": stamp,
			"cwd": seat.cwd, "isSidechain": false, "message": map[string]any{"role": "user", "content": "warm up"},
		},
		{
			"type": "assistant", "uuid": seat.sid[:8] + "-a", "sessionId": seat.sid, "timestamp": stamp,
			"cwd": seat.cwd, "isSidechain": false, "message": map[string]any{
				"role": "assistant", "model": "claude-fixture",
				"content": []map[string]string{{"type": "text", "text": "ready"}},
				"usage":   map[string]int{"input_tokens": 10, "output_tokens": 10},
			},
		},
	}
	var body bytes.Buffer
	for _, record := range records {
		line, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		body.Write(append(line, '\n'))
	}
	if err := os.WriteFile(seat.transcript, body.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(
		"tmux", "-S", seat.socketPath(), "-f", os.DevNull, "new-session", "-d", "-s", "main",
		"-x", "160", "-y", "48", "-c", seat.cwd, "exec claude --resume "+seat.sid,
	)
	command.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+ladder.configDir, "MOCK_ENGINE_SCENARIO="+ladder.scenario)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("start seat %s: %v: %s", name, err, output)
	}
	pid, err := seat.tmux("display-message", "-p", "#{pid}")
	if err != nil {
		t.Fatalf("seat %s server pid: %v", name, err)
	}
	seat.pid, err = strconv.Atoi(strings.TrimSpace(pid))
	if err != nil {
		t.Fatalf("seat %s server pid %q: %v", name, pid, err)
	}
	engine, err := seat.tmux("display-message", "-p", "-t", "main", "#{pane_pid}")
	if err != nil {
		t.Fatalf("seat %s engine pid: %v", name, err)
	}
	seat.enginePID, err = strconv.Atoi(strings.TrimSpace(engine))
	if err != nil {
		t.Fatalf("seat %s engine pid %q: %v", name, engine, err)
	}
	seat.waitPane("❯")
	ladder.waitRow(name, seat.socket, true)
	seat.pin()
	return seat
}

// waitRow waits until the fleet lists (or no longer lists) a live seat titled
// name on socket.
func (ladder *watchLadder) waitRow(name, socket string, live bool) {
	ladder.t.Helper()
	testwait.Until(
		ladder.t,
		fmt.Sprintf("the fleet to list %s on %s live=%v", name, socket, live),
		func() (bool, string) {
			rows, err := pfmchat.Rows(context.Background(), io.Discard, nil)
			found := false
			for index := range rows {
				row := headless.FromRow(rows[index])
				if row.Live && row.Name == name && row.Socket == socket {
					found = true
				}
			}
			if err == nil && found == live {
				return true, ""
			}
			var seen []string
			for index := range rows {
				row := headless.FromRow(rows[index])
				seen = append(
					seen,
					fmt.Sprintf("%s@%s/%s live=%v id=%s", row.Name, row.Socket, row.Pane, row.Live, row.ID),
				)
			}
			crumbs, _ := os.ReadDir(filepath.Join(ladder.jail.root, "sid"))
			var crumbNames []string
			for _, crumb := range crumbs {
				crumbNames = append(crumbNames, crumb.Name())
			}
			var warnings bytes.Buffer
			_, _ = pfmchat.Rows(context.Background(), &warnings, nil)
			probe := exec.Command("tmux", "-L", socket, "list-panes", "-a")
			probe.Env = append(os.Environ(), "TMUX=")
			listed, probeErr := probe.CombinedOutput()
			sockets, _ := os.ReadDir(ladder.jail.tmuxDir)
			for _, entry := range sockets {
				info, _ := entry.Info()
				fmt.Fprintf(&warnings, "; socket %s mode %v", entry.Name(), info.Mode())
			}
			fmt.Fprintf(&warnings, "; list-panes -L %s: %q err %v; TMUX_TMPDIR=%s PFM_TMUX_DIR=%s",
				socket, listed, probeErr, os.Getenv("TMUX_TMPDIR"), os.Getenv("PFM_TMUX_DIR"))
			return false, fmt.Sprintf("err %v; rows %q; crumbs %q; scan warnings %q",
				err, seen, crumbNames, warnings.String())
		},
	)
}

func (seat *ladderSeat) socketPath() string {
	return filepath.Join(seat.ladder.jail.tmuxDir, seat.socket)
}

func (seat *ladderSeat) tmux(arguments ...string) (string, error) {
	output, err := exec.Command("tmux", append([]string{"-S", seat.socketPath()}, arguments...)...).CombinedOutput()
	return string(output), err
}

func (seat *ladderSeat) waitPane(want string) {
	seat.ladder.t.Helper()
	testwait.Until(seat.ladder.t, fmt.Sprintf("seat %s pane to show %q", seat.name, want), func() (bool, string) {
		frame, _ := seat.tmux("capture-pane", "-p", "-t", "main")
		return strings.Contains(frame, want), frame
	})
}

// pin sets every transcript in the seat's project directory to the ladder's
// time, its mtime and the stamps of the rows written since the last pin, so the
// idle and quiet seconds a watch prints count the ladder's time. Each wait for a write pins once the write is on disk.
func (seat *ladderSeat) pin() {
	seat.ladder.t.Helper()
	project := filepath.Dir(seat.transcript)
	transcripts, err := filepath.Glob(filepath.Join(project, "*.jsonl"))
	if err != nil || len(transcripts) == 0 {
		seat.ladder.t.Fatalf("pin seat %s: no transcript in %s (%v)", seat.name, project, err)
	}
	now := seat.ladder.clock.Now()
	for _, path := range transcripts {
		seat.restamp(path, now)
		if err := os.Chtimes(path, now, now); err != nil {
			seat.ladder.t.Fatalf("pin %s to the ladder's time: %v", path, err)
		}
	}
}

// rowStamp is a row's timestamp as the mock engine and the seed write it.
var rowStamp = regexp.MustCompile(`"timestamp":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z"`)

// restamp rewrites in place, byte for byte as long, every stamp of path's whole
// rows that is not yet the ladder's: the mock engine stamps with the wall clock,
// the ladder counts its own.
func (seat *ladderSeat) restamp(path string, now time.Time) {
	seat.ladder.t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		seat.ladder.t.Fatalf("restamp %s: %v", path, err)
	}
	stamp := `"timestamp":"` + now.UTC().Format("2006-01-02T15:04:05.000Z") + `"`
	seat.stamps[stamp] = true
	file, err := os.OpenFile(path, os.O_WRONLY, 0o600)
	if err != nil {
		seat.ladder.t.Fatalf("restamp %s: %v", path, err)
	}
	for _, at := range rowStamp.FindAllIndex(content[:bytes.LastIndexByte(content, '\n')+1], -1) {
		if !seat.stamps[string(content[at[0]:at[1]])] && err == nil {
			_, err = file.WriteAt([]byte(stamp), int64(at[0]))
		}
	}
	if err := errors.Join(err, file.Close()); err != nil {
		seat.ladder.t.Fatalf("restamp %s: %v", path, err)
	}
}

// waitTranscript waits until the seat's current transcript holds want.
func (seat *ladderSeat) waitTranscript(want string) {
	seat.ladder.t.Helper()
	testwait.Until(seat.ladder.t, fmt.Sprintf("seat %s transcript to hold %q", seat.name, want), func() (bool, string) {
		content, _ := os.ReadFile(seat.transcript)
		return strings.Contains(string(content), want), string(content)
	})
	seat.pin()
}

func (seat *ladderSeat) typeLine(line string) {
	seat.ladder.t.Helper()
	if output, err := seat.tmux("send-keys", "-t", "main", "-l", line); err != nil {
		seat.ladder.t.Fatalf("type into %s: %v: %s", seat.name, err, output)
	}
	if output, err := seat.tmux("send-keys", "-t", "main", "Enter"); err != nil {
		seat.ladder.t.Fatalf("press Enter in %s: %v: %s", seat.name, err, output)
	}
}

// turn plays one whole turn and waits until its answer is on disk.
func (seat *ladderSeat) turn() {
	seat.ladder.t.Helper()
	seat.ladder.replies++
	reply := fmt.Sprintf("reply-%d", seat.ladder.replies)
	seat.typeLine(`mock-engine: [{"type":"turn","reply":"` + reply + `","busy_ms":0}]`)
	seat.waitTranscript(answered(reply))
}

// controlPath is the ladder scenario's control FIFO: each seat's mock engine
// reads its own, named for its process id.
func (ladder *watchLadder) controlPath() string {
	return filepath.Join(ladder.jail.root, "control", control.PIDToken)
}
