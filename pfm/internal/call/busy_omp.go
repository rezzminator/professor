package call

import (
	"github.com/charmbracelet/x/ansi"

	"github.com/rezzminator/professor/pfm/internal/lazyregexp"
)

// ompBusyPattern is the row omp 19.8.16 draws above its input while a turn runs. A tool may put words of its own
// there, so a miss proves nothing: a chat's own record is read before its screen.
var ompBusyPattern = lazyregexp.MustCompile(`(?m)^[^\pL\n]*Working…`)

func ompBusy(capture string) bool {
	return ompBusyPattern.MatchString(ansi.Strip(lastNonEmptyLines(capture, paneBusyTailLines)))
}
