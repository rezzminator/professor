package chatrouter

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/store"
	"github.com/rezzminator/professor/pfm/internal/testjail"
)

// An omp chat on a screen is asked itself, over its own socket, and its answer is the receipt or the refusal.
// crosschat only says which chat it is; it drives the reload of one that has neither a socket nor a terminal.
func TestReloadOfAnOMPChatOnAScreenAsksItsOMP(t *testing.T) {
	const (
		whoami = `whoami {"json":true}`
		moving = `{"text":"The chat moves to account 2 now"}`
		screen = "tmux:/t/om-1:%1"
	)
	for _, test := range []struct {
		name      string
		reload    ReloadRequest
		terminal  string
		session   string // of the asking shell
		says      string // "" for an omp that does not listen
		want      string
		wantErr   string
		wantSent  string
		wantAsked []string
	}{
		{
			name: "its own shell", reload: ReloadRequest{Account: 2, Effort: "XHigh", Cache: "5m", Then: []string{"go on"}},
			terminal: screen, session: "s1", says: moving, want: "The chat moves to account 2 now",
			wantSent: `{"account":2,"home":"/omp/2","effort":"xhigh","cache":"5m","then":["go on"],"calling":true}`,
		},
		{
			name: "another shell", reload: ReloadRequest{Socket: "/t/om-1", New: true, Hide: true, Force: true},
			terminal: screen, says: moving, want: "The chat moves to account 2 now",
			wantSent: `{"new":true,"hide":true,"force":true}`, wantAsked: []string{`ls {"json":true}`},
		},
		{
			name: "a window crosschat knows no terminal of", session: "s1", says: moving,
			want: "The chat moves to account 2 now", wantSent: `{"calling":true}`,
		},
		{
			name: "refused", terminal: screen, session: "s1", says: `{"text":"no login","refused":true}`,
			wantErr: "no login", wantSent: `{"calling":true}`,
		},
		{
			name: "a sub-agent's shell", terminal: screen, session: "s1-sub", says: moving,
			wantErr: "a sub-agent cannot reload the chat it works for: its main agent can",
		},
		{name: "an omp without the extension", terminal: screen, session: "s1", wantErr: errOMPSilent.Error()},
		{
			name: "no screen", session: "s1", want: "reload scheduled in place (reloading)",
			wantAsked: []string{whoami, `reload {"chat":"c1"}`},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := testjail.ShortRoot(t)
			var sent chan string
			if test.says != "" {
				sent = ompSaying(t, home, "s1", test.says)
			}
			row := map[string]any{"chat_id": "c1", "session_id": "s1", "engine": "omp", "terminal": test.terminal}
			answers := []FakeAnswer{{JSON: row}, {Text: "reloading"}}
			if test.reload.Socket != "" {
				answers[0].JSON = map[string]any{"chats": []any{row}}
			}
			verbs, fake := over(t, &pfmconfig.Runtime{
				Config: pfmconfig.Config{OMPAccounts: []pfmconfig.OMPAccount{{ID: 2, Home: "/omp/2"}}},
				Paths:  paths.Values{Home: home, StateDB: filepath.Join(home, "pfm.db")},
			}, answers...)
			verbs.Env.(*paths.MapEnv).Values[pfmengine.MustLookup(pfmengine.OMP).SessionEnv] = test.session

			got, err := verbs.Reload(context.Background(), test.reload)
			if got != test.want || errText(err) != test.wantErr {
				t.Errorf("Reload = %q, %q, want %q, %q", got, errText(err), test.want, test.wantErr)
			}
			wantAsked := test.wantAsked
			if wantAsked == nil {
				wantAsked = []string{whoami}
			}
			if told := asked(t, fake); !reflect.DeepEqual(told, wantAsked) {
				t.Errorf("asked %q, want %q", told, wantAsked)
			}
			order := ""
			select {
			case order = <-sent:
			default:
			}
			if order != test.wantSent {
				t.Errorf("sent %s, want %s", order, test.wantSent)
			}
		})
	}
}

// ompSaying listens as the reload extension of session's omp does and answers each order with answer.
func ompSaying(t *testing.T, home, session, answer string) chan string {
	t.Helper()
	path := ompReloadSocket(paths.Values{Home: home}, session)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	sent := make(chan string, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return // closed: nothing was asked
		}
		defer func() { _ = connection.Close() }()
		line, _ := bufio.NewReader(connection).ReadString('\n')
		sent <- strings.TrimSuffix(line, "\n")
		_, _ = connection.Write([]byte(answer + "\n"))
	}()
	return sent
}

// What a chat runs on after its omp restarted itself is what pfm's lists show, and the chat left behind is hidden.
func TestOMPMovedRecordsTheAccountAndHidesTheOldChat(t *testing.T) {
	rig := bearing(t)
	ctx := context.Background()
	values := rig.verbs.Runtime.Paths
	home := rig.verbs.Runtime.Config.OMPAccounts[0].Home
	if err := rig.verbs.OMPMoved(ctx, "new", home, "1h", "old"); err != nil {
		t.Fatal(err)
	}
	if err := rig.verbs.OMPMoved(ctx, "elsewhere", "/no/account", "", ""); err != nil {
		t.Fatal(err)
	}
	launches, err := fleetdb.OpenLaunches(ctx, values)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = launches.Close() }()
	launch, err := launches.LaunchFor(ctx, "new")
	if err != nil || launch.Account != 1 || launch.Engine != pfmengine.OMP || !launch.Cache1H {
		t.Errorf("the moved chat's record is %+v (%v), want omp account 1 at 1h", launch, err)
	}
	if _, err := launches.LaunchFor(ctx, "elsewhere"); !errors.Is(err, fleetdb.ErrNoLaunch) {
		t.Errorf("a home outside the roster was recorded (%v)", err)
	}
	database, err := store.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = database.Close() }()
	for session, want := range map[string]bool{"old": true, "new": false} {
		if _, hidden, err := database.Killed(ctx, session); err != nil || hidden != want {
			t.Errorf("%s hidden = %v (%v), want %v", session, hidden, err, want)
		}
	}
	if code := rig.verbs.OMPReloadEntry([]string{"shown", "old"}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("shown = %d", code)
	}
	if _, hidden, err := database.Killed(ctx, "old"); err != nil || hidden {
		t.Errorf("the resumed chat is hidden = %v (%v)", hidden, err)
	}
}
