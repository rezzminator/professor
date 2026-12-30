package chatrouter

import (
	"slices"
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
	"github.com/rezzminator/professor/pfm/internal/paths"
)

func TestDecodeSeatRecipeRefusesWhatNamesNoEngine(t *testing.T) {
	for _, test := range []struct{ raw, wantErr string }{
		{raw: `{"engine":"claude","binary":"claude","terminal":"tmux"}`},
		{raw: "", wantErr: "PFM_SEAT_RECIPE names no engine"},
		{raw: `{"engine":"claude"}`, wantErr: "PFM_SEAT_RECIPE names no engine"},
		{raw: `{"binary":"claude"}`, wantErr: "PFM_SEAT_RECIPE names no engine"},
		{raw: "{", wantErr: "read PFM_SEAT_RECIPE: unexpected end of JSON input"},
	} {
		if _, err := DecodeSeatRecipe(test.raw); errText(err) != test.wantErr {
			t.Errorf("DecodeSeatRecipe(%q) = %q, want %q", test.raw, errText(err), test.wantErr)
		}
	}
}

func TestEngineLauncher(t *testing.T) {
	for _, test := range []struct {
		engine       pfmengine.ID
		config, want string
	}{
		{engine: pfmengine.Claude, want: "#!/bin/sh\n[ -x '/b/pfm' ] || exec claude \"$@\"\n" +
			"case \"${TMUX_PANE:+${SHELL##*/}}\" in\n" +
			`zsh) exec "$SHELL" -c 'exec '"'"'/b/pfm'"'"' internal seat-engine --engine claude "$@"' seat-engine "$@" ;;` +
			"\nesac\nexec '/b/pfm' internal seat-engine --engine claude \"$@\"\n"},
		{engine: pfmengine.OpenCode, config: "/c.json", want: "#!/bin/sh\n[ -x '/b/pfm' ] || exec opencode \"$@\"\n" +
			"case \"${TMUX_PANE:+${SHELL##*/}}\" in\n" +
			`zsh) exec "$SHELL" -c 'exec '"'"'/b/pfm'"'"' --config '"'"'/c.json'"'"' internal seat-engine ` +
			`--engine opencode "$@"' seat-engine "$@" ;;` +
			"\nesac\nexec '/b/pfm' --config '/c.json' internal seat-engine --engine opencode \"$@\"\n"},
	} {
		if got := string(EngineLauncher("/b/pfm", pfmconfig.Config{Path: test.config}, test.engine)); got != test.want {
			t.Errorf("EngineLauncher(%s) = %q, want %q", test.engine, got, test.want)
		}
	}
}

// A chat started without a cache choice has none in its recipe: the one a later reload gives crosschat still
// reaches the engine, and one the terminal merely inherited does not.
func TestEnvNamesTakesAnOMPCacheGivenSince(t *testing.T) {
	const home, cache = "PI_CODING_AGENT_DIR", "PI_CACHE_RETENTION"
	for _, test := range []struct {
		name   string
		engine pfmengine.ID
		env    []string
		given  string
		want   []string
	}{
		{"given since", pfmengine.OMP, []string{home}, home + "," + cache, []string{home, cache}},
		{"named already", pfmengine.OMP, []string{home, cache}, home + "," + cache, []string{home, cache}},
		{"inherited", pfmengine.OMP, []string{home}, home, []string{home}},
		{"another engine's chat", pfmengine.Codex, []string{home}, cache, []string{home}},
	} {
		env := &paths.MapEnv{Values: map[string]string{envCrosschatGiven: test.given, cache: "short"}}
		if got := (SeatRecipe{Engine: test.engine, Env: test.env}).EnvNames(env); !slices.Equal(got, test.want) {
			t.Errorf("%s: EnvNames = %q, want %q", test.name, got, test.want)
		}
	}
}
