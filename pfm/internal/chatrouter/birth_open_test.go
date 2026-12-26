package chatrouter

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rezzminator/professor/pfm/internal/chat"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/fleetdb"
	"github.com/rezzminator/professor/pfm/internal/paths"
	"github.com/rezzminator/professor/pfm/internal/spawn"
)

// Opening a running chat shows it where it runs. A stored one is first given today's launch line, on the primary
// account, and is started in the terminal its door asks for; every door unhides it, and only a person's clears its
// unseen schedules.
func TestOpenShowsARunningChatAndStartsAStoredOne(t *testing.T) {
	ok := FakeAnswer{JSON: map[string]any{}}
	attach := []string{"tmux", "-S", "/run/cc-9", "attach"}
	shown := FakeAnswer{JSON: map[string]any{"terminal": "tmux:/run/cc-9:%0", "attach": attach}}
	const (
		look  = `status {"args":["w1"],"json":true}`
		again = `reload {"chat":"c1","home":"{home}/.cc/1"} +launch`
	)
	open := func(door string) func(Verbs, context.Context) (Opened, error) {
		return func(verbs Verbs, ctx context.Context) (Opened, error) { return verbs.Open(ctx, door, "w1") }
	}
	person := open("picker")
	for _, test := range []struct {
		name       string
		run        func(Verbs, context.Context) (Opened, error)
		row        map[string]any
		choice     spawn.BackendChoice
		primary    int  // the primary account set, 0 for none
		launched   int  // the account of its launch record
		gone       bool // its folder is
		answers    []FakeAnswer
		want       []string
		opened     Opened
		keepUnseen bool
		elsewhere  bool // its place's workspace is another than the caller's
		wantErr    string
	}{
		{
			name: "running, shown by its made-up name", row: map[string]any{"unnamed": true, "address": "c1-a"}, run: person,
			answers: []FakeAnswer{shown}, want: []string{look, `open {"args":["c1"],"json":true}`},
			opened: Opened{Attach: attach},
		},
		{
			name: "running, for an agent", run: open(DoorMCPOpen), answers: []FakeAnswer{shown},
			want: []string{look, `open {"args":["c1"],"detached":true,"json":true}`}, opened: Opened{Attach: attach}, keepUnseen: true,
		},
		{
			name: "switch to one just killed, still leaving", row: map[string]any{"killed_at": 5}, answers: []FakeAnswer{ok, shown},
			run:    func(verbs Verbs, ctx context.Context) (Opened, error) { return verbs.Switch(ctx, "w1") },
			choice: spawn.BackendChoice{Backend: "tmux"},
			want: []string{
				look, `unkill {"args":["c1"]}`,
				`switch {"args":["c1"],"json":true,"terminal":"tmux"} at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3`,
			},
			opened: Opened{Attach: attach},
		},
		{
			name: "stored, in tmux", run: person, row: map[string]any{"state": "ended"},
			choice: spawn.BackendChoice{Backend: "tmux"}, answers: []FakeAnswer{ok, shown},
			want: []string{
				look, again, `open {"args":["c1"],"json":true,"terminal":"tmux"} at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3`,
			},
			opened: Opened{Started: true, Attach: attach},
		},
		{
			name: "stored, on the primary account, not the one it had", run: person, primary: 2, launched: 1,
			row: map[string]any{"state": "ended", "home": "{home}/.cc/1"}, choice: spawn.BackendChoice{Backend: "tmux"},
			answers: []FakeAnswer{ok, shown}, opened: Opened{Started: true, Attach: attach},
			want: []string{
				look, `reload {"chat":"c1","home":"{home}/.cc/2"} +launch`,
				`open {"args":["c1"],"json":true,"terminal":"tmux"} at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3`,
			},
		},
		{
			name: "stored, with no primary set, on the first account", run: person, launched: 2,
			row: map[string]any{"state": "ended", "home": "{home}/.cc/2"}, choice: spawn.BackendChoice{Backend: "tmux"},
			answers: []FakeAnswer{ok, shown}, opened: Opened{Started: true, Attach: attach},
			want: []string{
				look, again, `open {"args":["c1"],"json":true,"terminal":"tmux"} at CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3`,
			},
		},
		{
			name: "stored, in the caller's own Herdr pane, its folder gone", run: person, gone: true,
			row:    map[string]any{"state": "ended"},
			choice: spawn.BackendChoice{Backend: "herdr", HerdrSocket: "/h.sock", InPlace: true},
			answers: []FakeAnswer{ok, {JSON: map[string]any{
				"run": []string{"claude", "--resume"}, "dir": "/gone", "env": []string{"A=1"},
			}}},
			want: []string{
				look, `reload {"chat":"c1","directory":"{home}","home":"{home}/.cc/1"} +launch`,
				`open {"args":["c1"],"here":true,"json":true} at HERDR_SOCKET_PATH=/h.sock`,
			},
			opened: Opened{
				Started: true, Run: []string{"claude", "--resume"}, Dir: "{home}", Env: []string{"A=1"},
				Warnings: []string{"opened in {home}: its own directory /gone is gone"},
			},
		},
		{
			name: "stored, asked from another place's Herdr pane", run: person, elsewhere: true,
			row:     map[string]any{"state": "ended"},
			choice:  spawn.BackendChoice{Backend: "herdr", HerdrSocket: "/h.sock", InPlace: true},
			answers: []FakeAnswer{ok, shown},
			want: []string{
				look, again, `open {"args":["c1"],"json":true,"terminal":"herdr"} at HERDR_SOCKET_PATH=/h.sock`,
			},
			opened: Opened{Started: true, Attach: attach},
		},
		{
			name: "a restored pane takes the chat over on the account it ran under", launched: 2,
			row: map[string]any{"state": "ended", "home": "{home}/.cc/2"},
			run: func(verbs Verbs, ctx context.Context) (Opened, error) {
				line, err := verbs.RestoredStart()(ctx, "w1", spawn.BackendChoice{Backend: "herdr", HerdrSocket: "/h.sock"})
				return Opened{
					Name: "w1", Seat: chat.CallTarget{Backend: "tmux", SocketPath: "/run/cc-9", Pane: "%0"},
					Started: true, Attach: []string{line},
				}, err
			},
			answers: []FakeAnswer{
				status(map[string]any{"state": "ended", "directory": "/"}), ok,
				{JSON: map[string]any{"run": []string{"claude", "--resume"}, "dir": "/"}},
			},
			want: []string{
				look, look, `reload {"chat":"c1","home":"{home}/.cc/2"} +launch`,
				`open {"args":["c1"],"here":true,"json":true} at HERDR_SOCKET_PATH=/h.sock`,
			},
			opened: Opened{Started: true, Attach: []string{"'exec' 'env' '-C' '/' 'claude' '--resume'"}},
		},
		{
			name: "a restored pane never takes a running chat", answers: []FakeAnswer{ok},
			run: func(verbs Verbs, ctx context.Context) (Opened, error) {
				return verbs.OpenUnder(ctx, "restored", "w1", Under{Here: &spawn.BackendChoice{Backend: "herdr"}})
			},
			want:    []string{look},
			wantErr: "chat w1 already runs; open it with pfm chat open w1",
		},
		{
			name: "a restored pane refused a killed chat leaves it hidden", answers: []FakeAnswer{ok},
			row: map[string]any{"killed_at": 5},
			run: func(verbs Verbs, ctx context.Context) (Opened, error) {
				return verbs.OpenUnder(ctx, "restored", "w1", Under{Here: &spawn.BackendChoice{Backend: "herdr"}})
			},
			want:    []string{look},
			wantErr: "chat w1 already runs; open it with pfm chat open w1",
		},
		{
			name: "killed and still leaving, shown in the caller's pane from a folder that is gone", run: person,
			row:     map[string]any{"killed_at": 5},
			choice:  spawn.BackendChoice{Backend: "herdr", HerdrSocket: "/h.sock", InPlace: true},
			answers: []FakeAnswer{ok, {JSON: map[string]any{"run": []string{"claude"}, "dir": "/gone"}}},
			want: []string{
				look, `unkill {"args":["c1"]}`, `open {"args":["c1"],"here":true,"json":true} at HERDR_SOCKET_PATH=/h.sock`,
			},
			opened: Opened{
				Run: []string{"claude"}, Dir: "{home}",
				Warnings: []string{"opened in {home}: its own directory /gone is gone"},
			},
		},
		{
			name: "refused by crosschat", run: person, want: []string{look, `open {"args":["c1"],"json":true}`},
			answers: []FakeAnswer{{Exit: 1, Text: "crosschat: open: it runs a headless turn", Failed: true}},
			wantErr: "open: it runs a headless turn",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t)
			home := rig.verbs.Runtime.Paths.Home
			row := map[string]any{"directory": rig.dir}
			for key, value := range test.row {
				if text, isText := value.(string); isText {
					value = strings.ReplaceAll(text, "{home}", home)
				}
				row[key] = value
			}
			if test.gone {
				row["directory"] = "/gone"
			}
			answers := append([]FakeAnswer{status(row)}, test.answers...)
			next := 0
			rig.fake.Answer = func(FakeCall) FakeAnswer { next++; return answers[next-1] }
			ctx := context.Background()
			if test.choice.Backend != "" {
				ctx = chat.WithPlacement(ctx, test.choice)
			}
			if test.launched != 0 {
				if err := fleetdb.RecordLaunch(ctx, rig.verbs.Runtime.Paths, fleetdb.Launch{
					SessionID: claudeID, Engine: pfmengine.Claude, Account: test.launched,
				}, 1); err != nil {
					t.Fatal(err)
				}
			}
			if test.primary != 0 {
				if err := fleetdb.SetClaudePrimaryAccount(ctx, rig.verbs.Runtime.Paths, test.primary, 1); err != nil {
					t.Fatal(err)
				}
			}
			seedUnseen(t, rig.verbs.Runtime.Paths)
			rig.verbs.OpensInPlace = func(_ context.Context, _ spawn.BackendChoice, _, id string) (bool, error) {
				if id != claudeID {
					t.Errorf("placed the open of %q, want %q", id, claudeID)
				}
				return !test.elsewhere, nil
			}
			got, err := test.run(rig.verbs, ctx)
			want := test.opened
			if test.wantErr == "" {
				want.Name = "w1"
				if len(want.Run) == 0 {
					want.Seat = chat.CallTarget{Backend: "tmux", SocketPath: "/run/cc-9", Pane: "%0"}
				}
			} else {
				got = Opened{}
			}
			want.Dir = strings.ReplaceAll(want.Dir, "{home}", home)
			for index, warning := range want.Warnings {
				want.Warnings[index] = strings.ReplaceAll(warning, "{home}", home)
			}
			got.Warnings = slices.DeleteFunc(
				got.Warnings,
				func(warning string) bool { // this rig stages no fleet prompt
					return strings.Contains(warning, "WITHOUT its system prompt file")
				},
			)
			if len(got.Warnings) == 0 {
				got.Warnings = nil
			}
			if errText(err) != test.wantErr || !reflect.DeepEqual(got, want) ||
				!reflect.DeepEqual(rig.told(t), test.want) {
				t.Fatalf("opened %+v, %q\ntold %q\nwant %+v, %q\ntold %q",
					got, errText(err), rig.told(t), want, test.wantErr, test.want)
			}
			if unseen := unseenSchedule(t, rig.verbs.Runtime.Paths); unseen != test.keepUnseen {
				t.Errorf("unseen schedule = %t, want %t", unseen, test.keepUnseen)
			}
		})
	}
}

// seedUnseen fires one schedule of claudeID, leaving it unseen.
func seedUnseen(t *testing.T, values paths.Values) {
	t.Helper()
	ctx := context.Background()
	state := fleetdb.OpenSharedState(ctx, values)
	created := time.Unix(1_800_000_000, 0)
	id, err := state.CreateSchedule(ctx, fleetdb.Schedule{
		SessionID: claudeID, Engine: "claude", Label: "w1", Prompt: "look", Interval: time.Hour, Created: created,
	})
	if err == nil {
		_, err = state.MarkScheduleFired(ctx, id, created.Add(time.Hour))
	}
	if err = errors.Join(err, state.Close()); err != nil {
		t.Fatal(err)
	}
}

func unseenSchedule(t *testing.T, values paths.Values) bool {
	t.Helper()
	state := fleetdb.OpenSharedState(context.Background(), values)
	unseen, err := state.UnseenScheduleSessionIDs(context.Background())
	if err = errors.Join(err, state.Close()); err != nil {
		t.Fatal(err)
	}
	return unseen[claudeID]
}

// A lookup that could not run is coded as one, never as a plain failure of the open.
func TestOpenCodesALookupThatCouldNotRun(t *testing.T) {
	verbs, _ := over(t, nil, FakeAnswer{Exit: 1, Text: "crosschat: status: the registry is locked", Failed: true})
	_, err := verbs.Open(context.Background(), "picker", "w1")
	status, code, message := refused(err)
	if status != "error" || code != 2 || message != "status: the registry is locked" {
		t.Fatalf("Open = %q %d %q, want error 2 %q", status, code, message, "status: the registry is locked")
	}
}
