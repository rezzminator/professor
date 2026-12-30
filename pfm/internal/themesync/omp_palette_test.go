package themesync

import (
	"slices"
	"testing"
)

// The strongest share of a tint every ink still reads on, the background
// itself when none does, and no ground at all for an ink that does not parse.
func TestOmpGroundKeepsItsInksReadable(t *testing.T) {
	for _, tc := range []struct {
		name, tint string
		weight     float64
		inks       []ompInk
		want       string
	}{
		{"a tint its ink reads on is kept whole", "#202020", 1, []ompInk{{"#ffffff", 7}}, "#202020"},
		{"a loud tint is weakened", "#808080", 1, []ompInk{{"#ffffff", 7}}, "#535353"},
		{"an ink nothing clears leaves the background", "#808080", 1, []ompInk{{"#111111", 7}}, "#000000"},
		{"an unparsable ink leaves the background", "#808080", 1, []ompInk{{"pink", 1}}, "#000000"},
	} {
		if got := ompGround("#000000", tc.tint, tc.weight, tc.inks...); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestOmpHueWithinMovesOnlyAHueOutsideItsArc(t *testing.T) {
	for _, tc := range []struct {
		name, colour string
		from, to     float64
		want         string
	}{
		{"red stays", "#ff0000", ompRedFrom, ompRedTo, "#ff0000"},
		{"an orange moves to the near end of red", "#ff8000", ompRedFrom, ompRedTo, "#ff3300"},
		{"a pink moves to the other end of red", "#ff0080", ompRedFrom, ompRedTo, "#ff0040"},
		{"a yellow moves to green", "#ffff00", ompGreenFrom, ompGreenTo, "#80ff00"},
		{"an unparsable colour is left to the lift", "pink", ompRedFrom, ompRedTo, "pink"},
	} {
		if got := ompHueWithin(tc.colour, tc.from, tc.to); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	if grey := try(parseColor(ompHueWithin("#808080", ompGreenFrom, ompGreenTo)))(t); grey.green <= grey.red {
		t.Errorf("a grey made green = %s, want it green", grey)
	}
}

func TestOmpRampClimbsOnDarkAndLight(t *testing.T) {
	for _, background := range []string{"#000000", "#2b2b2b", "#e5e5e5", "#ffffff"} {
		ramp := try(ompRamp("#808080", "#d77757", background, 7))(t)
		for index := 1; index < len(ramp); index++ {
			if low, high := ratio(t, ramp[index-1], background), ratio(t, ramp[index], background); high <= low {
				t.Errorf("on %s step %d %s stands out %.2f, step %d %s %.2f: not a ramp",
					background, index-1, ramp[index-1], low, index, ramp[index], high)
			}
		}
	}
	for _, bad := range [][2]string{{"pink", "#000000"}, {"#808080", "pink"}} {
		if ramp, err := ompRamp(bad[0], bad[0], bad[1], 7); err == nil {
			t.Errorf("a ramp of %q on %q = %q, want an error", bad[0], bad[1], ramp)
		}
	}
}

// A theme whose hues are all red, its accent or alike still gets six names
// told apart.
func TestOmpAgentInksFillWhatTheHuesLackFromTheWheel(t *testing.T) {
	avoid := []string{"#4080ff", "#ff4040"}
	hues := []string{"#4080ff", "#ff5050", "#40c040", "#42c242"}
	inks := try(ompAgentInks("x", hues, avoid, []string{"#000000"}, 6))(t)
	if len(inks) != 6 || inks[0] != "#40c040" || slices.Contains(inks, "#42c242") {
		t.Fatalf("inks = %q, want six, the one usable hue first", inks)
	}
	wantApart(t, inks, avoid)
	for _, bad := range [][]string{
		{"pink", "#ff0000", "#000000"}, {"#00ff00", "pink", "#000000"}, {"#00ff00", "#ff0000", "pink"},
	} {
		if got, err := ompAgentInks("x", bad[:1], bad[1:2], bad[2:], 6); err == nil {
			t.Errorf("inks of %q = %q, want an error", bad, got)
		}
	}
}

// wantApart asserts every ink is ompApart from the others and from avoid.
func wantApart(t *testing.T, inks, avoid []string) {
	t.Helper()
	for index, ink := range inks {
		var others [][3]float64
		for _, other := range append(slices.Clone(avoid), inks[:index]...) {
			others = append(others, ompOKLab(try(parseColor(other))(t)))
		}
		if near := ompNearest(try(parseColor(ink))(t), others); near < ompApart {
			t.Errorf("subagent%d %s is %.3f from %q or an earlier name, want %.2f", index+1, ink, near, avoid, ompApart)
		}
	}
}
