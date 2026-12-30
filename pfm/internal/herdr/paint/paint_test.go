package paint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/compose"
	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	claudeengine "github.com/rezzminator/professor/pfm/internal/engine/claude"
	codexengine "github.com/rezzminator/professor/pfm/internal/engine/codex"
	ompengine "github.com/rezzminator/professor/pfm/internal/engine/omp"
	opencodeengine "github.com/rezzminator/professor/pfm/internal/engine/opencode"
	"github.com/rezzminator/professor/pfm/internal/fleet"
	"github.com/rezzminator/professor/pfm/internal/gather"
	"github.com/rezzminator/professor/pfm/internal/headless"
	"github.com/rezzminator/professor/pfm/internal/herdr"
	"github.com/rezzminator/professor/pfm/internal/index"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

func TestMain(m *testing.M) {
	// The composition root wires the engines in production; a scan refuses an engine it cannot index.
	index.RegisterSource(pfmengine.Claude, claudeengine.Source{})
	index.RegisterSource(pfmengine.Codex, codexengine.Source{})
	index.RegisterSource(pfmengine.OpenCode, opencodeengine.Source{})
	index.RegisterSource(pfmengine.OMP, ompengine.Source{})
	gather.RegisterMatcher(pfmengine.Claude, claudeengine.Matcher{})
	gather.RegisterMatcher(pfmengine.Codex, codexengine.Matcher{})
	os.Exit(testjail.Run(m))
}

// claudeBusyPane is a Claude screen with a turn running.
const claudeBusyPane = "running\n· 4s · esc to interrupt\n"

type idleInspector struct{}

func (idleInspector) Inspect(context.Context, headless.Chat, time.Time) (headless.Status, error) {
	return headless.Status{}, nil
}

func (idleInspector) Rest(context.Context, headless.Chat, time.Time) (headless.Status, error) {
	return headless.Status{}, nil
}

func (idleInspector) Sweep() {}

// idleHost is a Host for a run that never reaches a chat.
func idleHost() Host {
	return Host{
		Inspector: func(*pfmconfig.Runtime) Inspector { return idleInspector{} },
		Screen: func(*pfmconfig.Runtime) (func(context.Context, headless.Chat) (string, error), error) {
			return nil, nil
		},
	}
}

// scanningHost is idleHost whose Scan reads the jailed fleet through the run's held store.
func scanningHost() Host {
	host := idleHost()
	host.Scan = func(
		ctx context.Context, database *store.Store, warn io.Writer, runtime *pfmconfig.Runtime,
	) (FleetScan, error) {
		scan, err := fleet.Scan(ctx, database, fleet.Request{
			View: compose.AllView, ReadOnly: true, Runtime: runtime,
		}, warn)
		if err != nil {
			return FleetScan{}, err
		}
		return FleetScan{Rows: scan.Output.Rows, Unreadable: scan.Live.UnreadableSockets}, nil
	}
	return host
}

type nativeChatRequest struct {
	ID     string                     `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

func nativeChatSocket(t *testing.T, handle func(nativeChatRequest) (any, string)) string {
	t.Helper()
	return nativeChatSocketPlaced(t, func(method, label string) (map[string]any, bool) {
		return testjail.HerdrWorkspaceReply(method, label, "w6")
	}, handle)
}

// A fake Herdr socket: workspaces answers workspace requests first, handle every other one.
func nativeChatSocketPlaced(
	t *testing.T,
	workspaces func(method, label string) (map[string]any, bool),
	handle func(nativeChatRequest) (any, string),
) string {
	t.Helper()
	socket := filepath.Join(testjail.ShortRoot(t), "herdr.sock")
	listener := got(net.Listen("unix", socket))(t)
	done := make(chan struct{})
	t.Cleanup(func() { _ = listener.Close(); <-done })
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			func() {
				defer func() { _ = conn.Close() }()
				var req nativeChatRequest
				if err := json.NewDecoder(conn).Decode(&req); err != nil {
					// A client past its deadline hangs up unheard, as with a real Herdr; the test's log asserts judge it.
					if errors.Is(err, io.EOF) {
						return
					}
					t.Errorf("decode native request: %v", err)
					return
				}
				var label string
				_ = json.Unmarshal(req.Params["label"], &label)
				if placed, handled := workspaces(req.Method, label); handled {
					_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": placed})
					return
				}
				result, code := handle(req)
				if code != "" {
					_, _ = fmt.Fprintf(
						conn,
						`{"id":%q,"ok":false,"error":{"code":%q,"message":"fixture refusal"}}`+"\n",
						req.ID,
						code,
					)
					return
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": result})
			}()
		}
	}()
	return socket
}

// seedClaudeChat writes a resumable Claude transcript into the jailed fleet's Claude root.
func seedClaudeChat(t *testing.T, root, id string) {
	t.Helper()
	directory := filepath.Join(root, "claude", "project")
	must(t, os.MkdirAll(directory, 0o700))
	line := got(json.Marshal(map[string]any{
		"type": "user", "cwd": "/work/project",
		"message": map[string]string{"content": "wire the verb layer through the fleet"},
	}))(t)
	content := string(line) + "\n"
	must(t, os.WriteFile(filepath.Join(directory, id+".jsonl"), []byte(content), 0o600))
}

func TestHerdrTabStartupFailureIsVisible(t *testing.T) {
	const badConfig = "load tab indicator runtime: config {config}: chat.herdrTabStatus must be emoji, text or off"
	const noSocket = "herdr indicators: no Herdr socket: HERDR_SOCKET_PATH is not set"
	for _, tc := range []struct {
		name, config, socket string
		want                 string   // the returned error, then stderr
		rows                 []string // every persisted error row, as session: message
	}{
		{
			name: "unreadable configuration", config: `{"version":2,"chat":{"herdrTabStatus":"invalid"}}`,
			socket: "endpoint", want: badConfig + "\n" + badConfig + "\n", rows: []string{"tab-status: " + badConfig},
		},
		{
			name: "no Herdr socket", config: `{"version":2}`,
			want: noSocket + "\n" + noSocket + "\n", rows: []string{"indicators: " + noSocket},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testjail.Fleet(t)
			path := filepath.Join(t.TempDir(), "pfm.config.json")
			must(t, os.WriteFile(path, []byte(tc.config), 0o600))
			t.Setenv("PFM_CONFIG", path)
			warnings := &bytes.Buffer{}
			lockDir := t.TempDir()
			err := Indicators(context.Background(), tc.socket, lockDir, warnings, idleHost())
			if got := strings.ReplaceAll(fmt.Sprintf("%v\n%s", err, warnings), path, "{config}"); got != tc.want {
				t.Fatalf("startup failure = %q, want %q", got, tc.want)
			}
			records := got(herdr.RecentErrors(lockDir, time.Time{}))(t)
			var rows []string
			for _, record := range records {
				rows = append(rows, record.Session+": "+strings.ReplaceAll(record.Message, path, "{config}"))
			}
			if !reflect.DeepEqual(rows, tc.rows) {
				t.Fatalf("persisted error rows = %q, want %q", rows, tc.rows)
			}
		})
	}
}
