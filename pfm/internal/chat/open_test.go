package chat

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/action"
	"github.com/rezzminator/professor/pfm/internal/cmdparse"
	"github.com/rezzminator/professor/pfm/internal/compose"
	"github.com/rezzminator/professor/pfm/internal/config"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// fakeOpenTmux is action.TmuxClient for the open doors' jailed tests: a box with no tmux server.
type fakeOpenTmux struct{}

func (fakeOpenTmux) ListPanes(context.Context, string) ([]action.ActionPane, error) {
	return nil, nil
}

func (fakeOpenTmux) ServerState(context.Context, string) (gather.ServerState, error) {
	return gather.ServerDead, nil
}

func (fakeOpenTmux) KillPane(context.Context, string, string) error { return nil }

func (fakeOpenTmux) KillServer(context.Context, string) error { return nil }

// emptyProcesses is an action.ProcessTable that reports no processes: a jailed
// open must never sweep the operator's real ones.
type emptyProcesses struct{}

func (emptyProcesses) Processes(context.Context, func([]string) bool) ([]action.Process, error) {
	return nil, nil
}

// An agent's row opens as the agent router's line, and its fired schedule is seen.
func TestOpenRowSendsAnAgentToItsRouter(t *testing.T) {
	root := testjail.Fleet(t)
	runtime, err := config.LoadRuntime("")
	if err != nil {
		t.Fatal(err)
	}
	const id = "22222222-2222-4222-8222-222222222222"
	seedUnseenSchedule(t, runtime, id)
	previous := newOpenExecutor
	t.Cleanup(func() { newOpenExecutor = previous })
	newOpenExecutor = func(dependencies action.Dependencies) (*action.Executor, error) {
		dependencies.Tmux, dependencies.Processes = fakeOpenTmux{}, emptyProcesses{}
		return previous(dependencies)
	}
	var stdout, stderr bytes.Buffer
	row := compose.Row{Kind: compose.Agent, ID: id, CWD: root}
	code := OpenRow(context.Background(), row, 1, false, &stdout, &stderr, &runtime)
	want := " pfm --config " + cmdparse.Quote(
		runtime.Config.Path,
	) + " internal agent-open --id '" + id + "' --cwd " + cmdparse.Quote(
		root,
	) + " --cache 5m --account 1\n"
	if _, got, _ := strings.Cut(stdout.String(), "SSH_CLIENT"); code != 0 || got != want || stderr.Len() != 0 {
		t.Fatalf("open = %d, line %q, told %q; want %q", code, stdout.String(), stderr.String(), want)
	}
	requireUnseen(t, runtime, id, false)
}

// seedCodexThread writes a resumable Codex rollout into a jailed fleet's Codex
// home, the shape the Codex index source reads: a user-sourced session_meta
// header and one prompt. The credentials beside it are what make the home a
// configured Codex ACCOUNT — without them the loaded runtime carries no Codex
// root at all and the scan cannot see the thread.
func seedCodexThread(t *testing.T, root, id string) {
	t.Helper()
	credentials := filepath.Join(root, "codex", "auth.json")
	if err := os.WriteFile(
		credentials,
		[]byte(`{"tokens":{"access_token":"jailed","account_id":"jailed-account"}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	rollout := filepath.Join(root, "codex", "sessions", "2030", "01", "02",
		"rollout-2030-01-02T03-04-05-"+id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(rollout), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"session_meta","payload":{"id":"` + id +
		`","thread_source":"user","cwd":"/work/codex-project"}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user",` +
		`"content":[{"type":"input_text","text":"resume me"}]}}` + "\n"
	if err := os.WriteFile(rollout, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedUnseenSchedule fires one schedule for sessionID in the jail's shared
// state database, leaving the session's unseen flag set.
func seedUnseenSchedule(t *testing.T, runtime config.Runtime, sessionID string) {
	t.Helper()
	ctx := context.Background()
	state := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			t.Errorf("close shared state: %v", err)
		}
	}()
	created := time.Unix(1_800_000_000, 0)
	scheduleID, err := state.CreateSchedule(ctx, fleetdb.Schedule{
		SessionID: sessionID, Engine: "claude", Label: "worker", Prompt: "check the build",
		Interval: time.Hour, Created: created,
	})
	if err != nil {
		t.Fatalf("create schedule for %q: %v", sessionID, err)
	}
	if changed, err := state.MarkScheduleFired(ctx, scheduleID, created.Add(time.Hour)); err != nil || !changed {
		t.Fatalf("MarkScheduleFired(%d) = %v, %v", scheduleID, changed, err)
	}
	requireUnseen(t, runtime, sessionID, true)
}

// requireUnseen fails unless the session's unseen-schedule flag reads want.
func requireUnseen(t *testing.T, runtime config.Runtime, sessionID string, want bool) {
	t.Helper()
	ctx := context.Background()
	state := fleetdb.OpenSharedState(ctx, runtime.Paths)
	defer func() {
		if err := state.Close(); err != nil {
			t.Errorf("close shared state: %v", err)
		}
	}()
	unseen, err := state.UnseenScheduleSessionIDs(ctx)
	if err != nil {
		t.Fatalf("read unseen schedules: %v", err)
	}
	if unseen[sessionID] != want {
		t.Fatalf("unseen schedule of %q = %t, want %t (all unseen: %v)", sessionID, unseen[sessionID], want, unseen)
	}
}
