package agentopen

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/rezzminator/professor/pfm/internal/deps"
	"github.com/rezzminator/professor/pfm/internal/testjail"
	"github.com/rezzminator/professor/pfm/internal/testwait"
	pfmtmux "github.com/rezzminator/professor/pfm/internal/tmux"
)

type fakeCommands struct {
	mu          sync.Mutex
	rows        map[string][]byte
	queries     []string
	resumes     []string
	views       []string
	attaches    []string
	resumeErr   error
	queryErr    error
	entered     chan struct{}
	continueRun chan struct{}
}

func (c *fakeCommands) QueryAgents(_ context.Context, config string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = append(c.queries, config)
	if c.queryErr != nil {
		return nil, c.queryErr
	}
	if row, found := c.rows[config]; found {
		return row, nil
	}
	return []byte("[]"), nil
}

func (c *fakeCommands) Resume(_ context.Context, config, cwd, id string, _ bool) error {
	c.mu.Lock()
	c.resumes = append(c.resumes, config+"|"+cwd+"|"+id)
	entered, wait := c.entered, c.continueRun
	err := c.resumeErr
	c.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if wait != nil {
		<-wait
	}
	return err
}

func (c *fakeCommands) View(_ context.Context, config, cwd string) error {
	c.mu.Lock()
	c.views = append(c.views, config+"|"+cwd)
	c.mu.Unlock()
	return nil
}

func (c *fakeCommands) Attach(_ context.Context, config, short string) error {
	c.mu.Lock()
	c.attaches = append(c.attaches, config+"|"+short)
	c.mu.Unlock()
	return nil
}

type fakeProcesses struct {
	mu   sync.Mutex
	rows []Process
	dead map[int]bool
	// reborn pids read dead on their first probe and alive after it: the
	// freed number handed to another process.
	reborn map[int]bool
	probes map[int]int
	parent string
}

func (p *fakeProcesses) Processes(context.Context, func([]string) bool) ([]Process, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Process(nil), p.rows...), nil
}

func (p *fakeProcesses) Alive(pid int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.probes == nil {
		p.probes = make(map[int]int)
	}
	p.probes[pid]++
	if p.reborn[pid] {
		return p.probes[pid] > 1
	}
	return !p.dead[pid]
}

func (p *fakeProcesses) ParentComm(int) string { return p.parent }

type fakeTmux struct {
	socket string
	err    error // the servers cannot be read
}

func (t fakeTmux) SocketForPID(context.Context, int) (string, error) { return t.socket, t.err }
func (t fakeTmux) Attach(context.Context, string) error              { return nil }

func newTestOpener(t *testing.T, commands Commands, processes Processes, tmux Tmux) *Opener {
	t.Helper()
	home := filepath.Join(t.TempDir(), "home")
	return New(Dependencies{
		SIDDir: filepath.Join(t.TempDir(), "sid"), Home: home,
		Accounts: []Account{
			{ID: 1},
			{ID: 2, ConfigDir: filepath.Join(home, ".cc", "2")},
			{ID: 3, ConfigDir: filepath.Join(home, ".cc", "3")},
		},
		Commands: commands, Processes: processes, Tmux: tmux, Stderr: &bytes.Buffer{},
	})
}

func TestNewDoesNotInventAnAccountRoster(t *testing.T) {
	opener := New(Dependencies{
		Home: t.TempDir(), Commands: &fakeCommands{},
		Processes: &fakeProcesses{}, Tmux: fakeTmux{},
	})
	if len(opener.accounts) != 0 {
		t.Fatalf("New() accounts=%#v, want an empty config-owned roster", opener.accounts)
	}
	err := opener.Open(context.Background(), Request{ID: "fixture", CWD: "/work"})
	if err == nil || err.Error() != "agent opener configured account roster is empty" {
		t.Fatalf("Open() error=%v, want empty-roster failure", err)
	}
}

func registry(session, name, pid, status string) string {
	return `[{"sessionId":"` + session + `","name":"` + name + `","pid":` + pid + `,"status":"` + status + `"}]`
}

func claudeOn(pid int, flag, session string) []Process {
	return []Process{{PID: pid, Argv: []string{"claude", flag, session}}}
}

func TestOpenDecidesBetweenResumeViewAttachAndRefusal(t *testing.T) {
	const (
		id        = "11111111-1111-4111-8111-111111111111"
		launch    = "11111111-2222-4333-8444-555555555555"
		continued = "66666666-7777-4888-8999-aaaaaaaaaaaa"
	)
	unreadable := `[{"sessionId":"other","name":"other","pid":9,"status":"idle"},` +
		`{"sessionId":"` + id + `","name":"worker","pid":"nine","status":"idle"}]`
	for _, test := range []struct {
		name      string
		registry  string
		queryErr  error
		processes *fakeProcesses
		socket    string
		tmuxErr   error
		continued bool // Claude Code continued the launch chat in a new session
		id        string
		account   int
		wantErr   string
		resumed   bool // one resume, on account 2
		views     []string
		attaches  []string
		probes    int  // times the registry row's pid 42 is probed
		quiet     bool // nothing but the returned line reaches the operator
	}{
		{
			name: "the row's pid is dead", registry: registry(id, "worker", "42", "idle"), id: id, account: 2,
			processes: &fakeProcesses{rows: claudeOn(42, "--resume", id), dead: map[int]bool{42: true}},
			resumed:   true, probes: 1,
		},
		{
			// the take-over must not act on the pid a second time
			name: "the row's pid is reused after the probe", registry: registry(id, "worker", "42", "idle"),
			processes: &fakeProcesses{rows: claudeOn(42, "--resume", id), reborn: map[int]bool{42: true}},
			id:        id, account: 2, resumed: true, probes: 1,
		},
		{
			name: "a stale busy row opens the agent view", registry: registry(id, "busy", "43", "busy"), id: id,
			processes: &fakeProcesses{rows: claudeOn(43, "--resume", id), dead: map[int]bool{43: true}},
			views:     []string{"|/jail/project"},
		},
		{
			name: "a tmux resident agent attaches", registry: registry(id, "resident", "45", "idle"), id: id,
			processes: &fakeProcesses{rows: claudeOn(45, "--resume", id)}, socket: "cc-probe-1",
		},
		{
			name: "a live agent outside pfm gets one actionable line", registry: registry(id, "rough-seas", "46", "busy"),
			processes: &fakeProcesses{rows: claudeOn(46, "--resume", id), parent: "codex-app-server"}, id: id,
			wantErr: "⚙ rough-seas: running outside pfm (pid 46, parent codex-app-server) — " +
				"no pane to attach; kill 46 and open the row to resume it in a pane",
			quiet: true,
		},
		{
			name: "a live background agent is attached, however it stands", id: id, account: 2,
			registry: `[{"sessionId":"` + id + `","id":"11111111","kind":"background","name":"worker","pid":49,` +
				`"status":"idle","state":"done"}]`,
			processes: &fakeProcesses{parent: "claude bg-pty-host"}, attaches: []string{"|11111111"},
		},
		{
			name: "a live background agent is attached where no tmux server can be read", id: id, account: 2,
			registry:  `[{"sessionId":"` + id + `","id":"11111111","kind":"background","name":"worker","pid":49}]`,
			processes: &fakeProcesses{}, tmuxErr: errors.New("no tmux directory"), attaches: []string{"|11111111"},
		},
		{
			name: "a finished background agent whose process is gone resumes", id: id, account: 2,
			registry:  `[{"sessionId":"` + id + `","id":"11111111","kind":"background","name":"worker","state":"done"}]`,
			processes: &fakeProcesses{}, resumed: true,
		},
		{
			name: "an unreadable pid with no live holder is taken over", registry: unreadable, id: id, account: 2,
			processes: &fakeProcesses{}, resumed: true,
		},
		{
			name: "an unreadable pid with a live holder is refused", registry: unreadable, id: id, account: 2,
			processes: &fakeProcesses{rows: claudeOn(51, "--resume", id)},
			wantErr: "registry row for " + id +
				` has an unreadable pid "nine", and a live claude holds it — refusing the double-resume`,
		},
		{
			name: "every registry query failing is not absence", queryErr: errors.New("registry unavailable"),
			processes: &fakeProcesses{}, id: id, account: 1,
			wantErr: "no agent registry answered completely for " + id + " — refusing to treat an error as absence",
		},
		{
			name: "a holder on the launch id refuses the double resume", continued: true, id: continued, account: 1,
			processes: &fakeProcesses{rows: claudeOn(47, "--session-id", launch)},
			wantErr: "no registry row for " + continued +
				", but a live claude holds it — refusing the double-resume",
		},
		{
			name: "a registry row on the launch id attaches to its pane", registry: registry(launch, "moved", "48", "idle"),
			processes: &fakeProcesses{rows: claudeOn(48, "--session-id", launch)}, socket: "cc-probe-2",
			continued: true, id: continued, account: 1,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			commands := &fakeCommands{queryErr: test.queryErr}
			if test.registry != "" {
				commands.rows = map[string][]byte{"": []byte(test.registry)}
			}
			opener := newTestOpener(t, commands, test.processes, fakeTmux{socket: test.socket, err: test.tmuxErr})
			var stderr bytes.Buffer
			opener.stderr = &stderr
			if test.continued {
				opener.continuationTail = func(_ context.Context, session string) (string, error) {
					if session == launch {
						return continued, nil
					}
					return session, nil
				}
			}
			request := Request{ID: test.id, CWD: "/jail/project", PrimaryAccount: test.account}
			var got string
			if err := opener.Open(context.Background(), request); err != nil {
				got = err.Error()
			}
			var resumes []string
			if test.resumed {
				resumes = []string{filepath.Join(opener.home, ".cc", "2") + "|/jail/project|" + test.id}
			}
			if got != test.wantErr || !slices.Equal(commands.resumes, resumes) ||
				!slices.Equal(commands.views, test.views) || !slices.Equal(commands.attaches, test.attaches) {
				t.Fatalf(
					"Open() error=%q resumes=%q views=%q attaches=%q, want error %q resumes %q views %q attaches %q",
					got,
					commands.resumes,
					commands.views,
					commands.attaches,
					test.wantErr,
					resumes,
					test.views,
					test.attaches,
				)
			}
			if probes := test.processes.probes[42]; probes != test.probes {
				t.Fatalf("pid 42 probed %d times, want %d", probes, test.probes)
			}
			if test.quiet && stderr.Len() != 0 {
				t.Fatalf("the path emitted extra lines: %q", stderr.String())
			}
		})
	}
}

func TestSocketForPIDSuppressesPerSocketProbeFailures(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{"cc-dead-one", "cc-dead-two"} {
		if err := os.WriteFile(filepath.Join(directory, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// tmux's own word for a socket nothing listens on.
	dead := testjail.TmuxRunner(deps.RunResult{ExitCode: 1, Stderr: []byte("no server running on /tmp/cc-dead\n")})
	var stderr bytes.Buffer
	tmux := RealTmux{Binary: "tmux", Dir: directory, Stderr: &stderr}
	socket, err := tmux.SocketForPID(pfmtmux.WithClientRunner(context.Background(), dead), 46)
	if err != nil || socket != "" {
		t.Fatalf("SocketForPID() socket=%q err=%v", socket, err)
	}
	if stderr.Len() != 0 {
		t.Fatalf("dead socket probes leaked to operator: %q", stderr.String())
	}
}

func TestOpenPerUUIDMutexHasOneWinner(t *testing.T) {
	id := "33333333-3333-4333-8333-333333333333"
	entered := make(chan struct{}, 1)
	commands := &fakeCommands{rows: map[string][]byte{}, entered: entered, continueRun: make(chan struct{})}
	processes := &fakeProcesses{dead: map[int]bool{}}
	first := newTestOpener(t, commands, processes, fakeTmux{})
	second := &Opener{
		sidDir:    first.sidDir,
		home:      first.home,
		commands:  commands,
		processes: processes,
		tmux:      fakeTmux{},
		stderr:    &bytes.Buffer{},
	}
	results := make(chan error, 2)
	go func() { results <- first.Open(context.Background(), Request{ID: id}) }()
	<-entered
	go func() { results <- second.Open(context.Background(), Request{ID: id}) }()
	var resultsSeen []error
	closed := false
	for len(resultsSeen) < 2 {
		err, _ := testwait.Receive(t, "a mutex contender to return", results)
		resultsSeen = append(resultsSeen, err)
		if errors.Is(err, ErrBusy) && !closed {
			close(commands.continueRun)
			closed = true
		}
	}
	if !closed {
		close(commands.continueRun)
	}
	busy := false
	other := false
	for _, err := range resultsSeen {
		if errors.Is(err, ErrBusy) {
			busy = true
		}
		if err != nil && !errors.Is(err, ErrBusy) {
			other = true
		}
	}
	if !busy || other {
		t.Fatalf("mutex results busy=%v other=%v", busy, other)
	}
}
