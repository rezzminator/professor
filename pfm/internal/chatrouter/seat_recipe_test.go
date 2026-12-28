package chatrouter

import (
	"testing"

	pfmconfig "github.com/rezzminator/professor/pfm/internal/config"
	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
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
