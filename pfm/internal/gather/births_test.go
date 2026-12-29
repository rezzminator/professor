package gather

import (
	"testing"
)

func TestBirthsLookBackTwoLooksAndNeverPastANewStart(t *testing.T) {
	type look struct {
		last, from int
		known      bool
	}
	var births Births
	for index, want := range []look{
		{last: 100},
		{last: 100}, // nothing to look back to yet
		{last: 130, from: 101, known: true},
		{last: 130, from: 101, known: true}, // none since, those of the look before again
		{last: 130, from: 131, known: true},
		{last: 7},
		{last: 9}, // the pids began again
		{last: 12, from: 8, known: true},
		{last: 0},
		{last: 15},
		{last: 16}, // a look that could not tell
		{last: 17, from: 16, known: true},
	} {
		if from, known := births.window(want.last); known != want.known || known && from != want.from {
			t.Fatalf(
				"look %d at %d: from %d, known %t; want %d, %t",
				index,
				want.last,
				from,
				known,
				want.from,
				want.known,
			)
		}
	}
}

// On either kernel a jail's tree tells no births: whoever asks lists it whole.
func TestAJailTellsNoBirths(t *testing.T) {
	births := Births{Proc: t.TempDir()}
	for look := range 4 {
		if pids, known, err := births.Look(); len(pids) != 0 || known || err != nil {
			t.Fatalf("look %d = %v, known %t, %v", look, pids, known, err)
		}
	}
}
