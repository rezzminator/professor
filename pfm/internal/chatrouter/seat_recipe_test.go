package chatrouter

import (
	"testing"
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
