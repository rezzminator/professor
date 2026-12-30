package call

import (
	"testing"

	pfmengine "github.com/rezzminator/professor/pfm/internal/engine"
)

func TestOMPBusyIsItsWorkingRow(t *testing.T) {
	for screen, want := range map[string]bool{
		"an answer\n\n ⠋ Working…\n╭──────╮\n│ > │\n╰──────╯\n":   true,
		"I read 27,615 tokens · 12s\n╭──────╮\n│ > │\n╰──────╯\n": false,
		"She said Working… twice\n╭──────╮\n":                     false,
	} {
		if got := IsBusyFor(pfmengine.OMP, screen); got != want {
			t.Errorf("busy = %v for %q", got, screen)
		}
	}
}
