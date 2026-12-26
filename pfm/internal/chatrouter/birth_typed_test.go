package chatrouter

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

// A typed chat becomes this process where its terminal can show it, the values of its environment kept out of the
// command line; anywhere else crosschat starts it, and what it refuses is the error.
func TestTypedIsThisProcessWhereItsTerminalCanShowIt(t *testing.T) {
	inPlace := inHerdr()
	inPlace.Choice.InPlace = true
	const line = " --bin {launcher} --directory {dir} --engine claude --env A --env PFM_SEAT_RECIPE " +
		"--first --resume --first two words "
	for _, test := range []struct {
		name     string
		terminal Terminal
		detached bool
		answers  []FakeAnswer
		command  string
		place    string // where crosschat is told to start it
		want     []string
		wantErr  string
	}{
		{
			name: "in its own pane", terminal: inPlace, command: "crosschat new" + line + "--here --home /h --model opus -- --verbose",
			place: "HERDR_SOCKET_PATH=/h.sock",
		},
		{
			name: "a client of its server", terminal: inTmux(),
			command: "crosschat new --attach" + line + "--home /h --model opus --terminal tmux -- --verbose",
			place:   "CROSSCHAT_TMUX_SOCKET={home}/tmux/cc-1-2-3",
		},
		{
			name: "with no terminal", terminal: inTmux(), detached: true, answers: []FakeAnswer{{JSON: map[string]any{}}},
			want: []string{
				`new {"directory":"{dir}","engine":"claude","first":["--resume","two words"],"home":"/h","json":true,` +
					`"model":"opus","terminal":"tmux"}` + tmuxPlace,
			},
		},
		{
			name: "refused in a tab", terminal: inHerdr(),
			answers: []FakeAnswer{{Exit: 1, Text: "crosschat: new: no room", Failed: true}}, wantErr: "new: no room",
			want: []string{
				`new {"directory":"{dir}","engine":"claude","first":["--resume","two words"],"home":"/h","json":true,` +
					`"model":"opus","terminal":"herdr"} +launch at HERDR_SOCKET_PATH=/h.sock`,
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := bearing(t, test.answers...)
			command, err := rig.verbs.Typed(context.Background(), TypedRequest{
				Terminal:  test.terminal,
				Recipe:    SeatRecipe{Engine: pfmengine.Claude, Binary: "claude"},
				Directory: rig.dir,
				Home:      "/h",
				Env:       []string{"A=secret"},
				Args:      []string{"--model", "opus", "--verbose"},
				Words:     []string{"--resume", "two words"},
				Detached:  test.detached,
			})
			if errText(err) != test.wantErr {
				t.Fatalf("Typed = %q, want %q", errText(err), test.wantErr)
			}
			if told := rig.told(t); !slices.Equal(told, append([]string{}, test.want...)) {
				t.Errorf("crosschat was told %q, want %q", told, test.want)
			}
			if test.command == "" {
				if command != nil {
					t.Fatalf("this process is to become %q, want none", command.Argv)
				}
				return
			}
			if _, err := readCommand(command.Argv[1:]); err != nil {
				t.Error(err)
			}
			home := rig.verbs.Runtime.Paths.Home
			got := strings.NewReplacer(rig.verbs.Env.Get(EnvBin), "crosschat", rig.verbs.Runtime.Paths.SeatLauncher(),
				"{launcher}", rig.dir, "{dir}").Replace(strings.Join(command.Argv, " "))
			if got != test.command {
				t.Errorf("this process becomes\n%s\nwant\n%s", got, test.command)
			}
			var held []string
			for _, entry := range command.Env {
				if strings.HasPrefix(entry, "A=") || entry == strings.ReplaceAll(test.place, "{home}", home) {
					held = append(held, entry)
				}
			}
			slices.Sort(held)
			if want := []string{
				"A=secret",
				strings.ReplaceAll(test.place, "{home}", home),
			}; !reflect.DeepEqual(
				held,
				want,
			) {
				t.Errorf("its environment holds %q, want %q", held, want)
			}
		})
	}
}
