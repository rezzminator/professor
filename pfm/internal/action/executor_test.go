package action

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/obs"
)

type fakeActionTmux struct {
	mutex        sync.Mutex
	panes        map[string][]ActionPane
	alive        map[string]bool
	listErr      map[string]error
	killedPanes  []string
	killedServer []string
}

func (tmux *fakeActionTmux) ListPanes(
	_ context.Context,
	socket string,
) ([]ActionPane, error) {
	tmux.mutex.Lock()
	defer tmux.mutex.Unlock()
	if err := tmux.listErr[socket]; err != nil {
		return nil, err
	}
	if !tmux.alive[socket] {
		return nil, errors.New("dead socket")
	}
	return append([]ActionPane(nil), tmux.panes[socket]...), nil
}

func (tmux *fakeActionTmux) ServerState(
	_ context.Context,
	socket string,
) (gather.ServerState, error) {
	tmux.mutex.Lock()
	defer tmux.mutex.Unlock()
	if tmux.alive[socket] {
		return gather.ServerAlive, nil
	}
	return gather.ServerDead, nil
}

func (tmux *fakeActionTmux) KillPane(
	_ context.Context,
	socket, paneID string,
) error {
	tmux.mutex.Lock()
	defer tmux.mutex.Unlock()
	tmux.killedPanes = append(tmux.killedPanes, socket+"\t"+paneID)
	panes := tmux.panes[socket]
	kept := panes[:0]
	for _, pane := range panes {
		if pane.PaneID != paneID {
			kept = append(kept, pane)
		}
	}
	tmux.panes[socket] = kept
	if len(kept) == 0 {
		tmux.alive[socket] = false
	}
	return nil
}

func (tmux *fakeActionTmux) KillServer(
	_ context.Context,
	socket string,
) error {
	tmux.mutex.Lock()
	defer tmux.mutex.Unlock()
	tmux.killedServer = append(tmux.killedServer, socket)
	tmux.alive[socket] = false
	delete(tmux.panes, socket)
	return nil
}

type fakeProcesses struct {
	processes []Process
	mutex     sync.Mutex
}

func (processes *fakeProcesses) Processes(
	context.Context, func([]string) bool,
) ([]Process, error) {
	processes.mutex.Lock()
	defer processes.mutex.Unlock()
	return append([]Process(nil), processes.processes...), nil
}

func TestSoloReapsPaneAndAloneServer(t *testing.T) {
	jailAction(t)
	id := "33333333-3333-4333-8333-333333333333"
	sidDir := os.Getenv("PFM_SID_DIR")
	for name, content := range map[string]string{
		"cc-200-1-1.%2": "/tx/" + id + ".jsonl",
		"cc-300-1-1":    "/tx/" + id + ".jsonl",
		"cc-400-1-1":    "/tx/" + id + ".jsonl",
		"cc-500-1-1":    "/tx/" + id + ".jsonl",
	} {
		writeActionFile(t, filepath.Join(sidDir, name), content)
	}
	tmux := &fakeActionTmux{
		alive: map[string]bool{
			"cc-200-1-1": true,
			"cc-300-1-1": true,
			"cc-400-1-1": true,
			// A successful probe with no panes is the cleanup case; a
			// failed probe is covered separately and must preserve its crumb.
			"cc-500-1-1": true,
		},
		panes: map[string][]ActionPane{
			"cc-200-1-1": {
				{PaneID: "%2", TTY: "pts/2"},
				{PaneID: "%9", TTY: "pts/9"},
			},
			"cc-300-1-1": {{PaneID: "%3", TTY: "pts/3"}},
			"cc-400-1-1": {
				{PaneID: "%4", TTY: "pts/4"},
				{PaneID: "%5", TTY: "pts/5"},
			},
		},
	}
	var stderr bytes.Buffer
	executor, err := New(Dependencies{
		Tmux:      tmux,
		Processes: &fakeProcesses{},
		Stderr:    &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.Solo(
		context.Background(),
		id,
	); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(
		tmux.killedPanes,
		[]string{"cc-200-1-1\t%2"},
	) {
		t.Fatalf("killed panes = %q", tmux.killedPanes)
	}
	if !reflect.DeepEqual(tmux.killedServer, []string{"cc-300-1-1"}) {
		t.Fatalf("killed servers = %q", tmux.killedServer)
	}
	for _, name := range []string{
		"cc-200-1-1.%2",
		"cc-300-1-1",
		"cc-400-1-1",
		"cc-500-1-1",
	} {
		if _, err := os.Stat(filepath.Join(sidDir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("crumb %s remains: %v", name, err)
		}
	}
}

// TestSoloRecordsATransition: Solo is a multi-state coordinator over the
// state door — one comp=state record on completion, never the crumb or
// process content it walked.
func TestSoloRecordsATransition(t *testing.T) {
	jailAction(t)
	ctx, recorder := obs.Test(t)
	executor, err := New(Dependencies{
		Tmux:      &fakeActionTmux{alive: map[string]bool{}},
		Processes: &fakeProcesses{},
		Stderr:    io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := executor.Solo(ctx, "99999999-9999-4999-8999-999999999999"); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, record := range recorder.Records() {
		if record.Message != "state.transition" {
			continue
		}
		if kind, _ := record.Field("kind"); kind != "action" {
			continue
		}
		found = true
	}
	if !found {
		t.Fatalf("Solo() wrote no comp=state record: %s", recorder.Raw())
	}
}

// TestOpenRecordsATransition: Open walks the state door through
// internal/obs (spec § Middleware, `state`) — requested to opened on a
// successful open, comp=state, never the pane content it opened.
func TestOpenRecordsATransition(t *testing.T) {
	home := t.TempDir()
	jailAction(t)
	ctx, recorder := obs.Test(t)
	id := "88888888-8888-4888-8888-888888888888"
	writeActionFile(t, filepath.Join(os.Getenv("PFM_SID_DIR"), "cc-200-1-1"), "/tx/"+id+".jsonl")
	tmux := &fakeActionTmux{
		alive: map[string]bool{"cc-200-1-1": true},
		panes: map[string][]ActionPane{"cc-200-1-1": {{PaneID: "%2"}}},
	}
	executor, err := New(Dependencies{Tmux: tmux, Processes: &fakeProcesses{}, Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	line, err := openWithTestConfig(executor, ctx, Request{
		Row: compose.Row{
			Kind: compose.Agent,
			ID:   id,
			CWD:  "/work/agent",
		},
		PrimaryAccount: 1,
		Home:           home,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The other pane holding the agent is closed before its router runs.
	want := hygiene + " pfm internal agent-open --id '" + id + "' --cwd '/work/agent' --cache 5m --account 1"
	if line != want || !reflect.DeepEqual(tmux.killedServer, []string{"cc-200-1-1"}) {
		t.Fatalf("Open() = %q, closed %q; want %q", line, tmux.killedServer, want)
	}
	var found bool
	for _, record := range recorder.Records() {
		if record.Message != "state.transition" {
			continue
		}
		if kind, _ := record.Field("kind"); kind != "action" {
			continue
		}
		if next, _ := record.Field("next"); next == "opened" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Open() wrote no action->opened transition: %s", recorder.Raw())
	}
}

func jailAction(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, directory := range []string{
		filepath.Join(root, "sid"),
		filepath.Join(root, "tmux"),
		filepath.Join(root, "home"),
		filepath.Join(root, "claude"),
		filepath.Join(root, "codex"),
	} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("TMUX_TMPDIR", filepath.Join(root, "tmp"))
	t.Setenv("PFM_CACHE_DB", filepath.Join(root, "pfm-cache.db"))
	t.Setenv("PFM_SID_DIR", filepath.Join(root, "sid"))
	t.Setenv("PFM_CLAUDE_ROOTS", filepath.Join(root, "claude"))
	t.Setenv("PFM_CODEX_ROOT", filepath.Join(root, "codex"))
	t.Setenv("PFM_TMUX_DIR", filepath.Join(root, "tmux"))
	// A chat server loads the user's ~/.tmux.conf in real life; a fixture must
	// not, or the machine it runs on steers the test.
	t.Setenv("PFM_HOME", filepath.Join(root, "home"))
	return root
}

// A booting seat has no transcript to resume: Enter attaches to its server, and a row with no socket, or a
// kind crosschat opens, is refused.
func TestOpenAttachesABootingSeat(t *testing.T) {
	jailAction(t)
	executor, err := New(Dependencies{Tmux: &fakeActionTmux{}, Processes: &fakeProcesses{}, Stderr: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		row       compose.Row
		line, err string
	}{
		{compose.Row{Kind: compose.Booting, Socket: "cc-1", SessionName: "seat"}, "TMUX= tmux -L 'cc-1' attach -t 'seat'", ""},
		{compose.Row{Kind: compose.Booting, Socket: "cc-1"}, "TMUX= tmux -L 'cc-1' attach -t 'cc-1'", ""},
		{compose.Row{Kind: compose.Booting}, "", "live action requires a socket"},
		{compose.Row{Kind: compose.Booting, Socket: "cc-1\x00"}, "", "action values cannot contain NUL"},
		{compose.Row{Kind: compose.LiveClaude, Socket: "cc-1"}, "", "row kind live-claude is not opened here"},
	} {
		line, err := executor.Open(context.Background(), Request{Row: test.row})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if line != test.line || got != test.err {
			t.Errorf("Open(%+v) = %q, %q; want %q, %q", test.row, line, got, test.line, test.err)
		}
	}
}
